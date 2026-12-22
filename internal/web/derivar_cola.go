package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/a-h/templ"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/onboarding"
	"jighub/internal/quota"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Derivar con turno: se copia al momento si se puede; si la persona ya tiene una copia en marcha o jig no admite más, la petición
// pasa a la cola (jobs.CopyArgs) y esta página cuenta cómo va. La petición web no espera.

// copyQueued es «ahora no, más tarde»: no hay turno o jig pide esperar (jobs.CopyWait).
type copyQueued struct{ wait jobs.CopyWait }

func (copyQueued) Error() string { return "la copia espera turno" }

// queuedIfBusy convierte en copyQueued el fallo de jig tras el que una copia se repite.
func queuedIfBusy(err error) (copyQueued, bool) {
	after, unexplained, ok := jigd.CopyRetry(err)
	return copyQueued{jobs.CopyWait{After: after, Unexplained: unexplained}}, ok
}

// copyNow hace la copia si hay turno; copyQueued si hay que esperar. dest es el contexto de la organización destino.
func (s *Server) copyNow(dest context.Context, ref ProjectRef, u store.User, org store.Organization, in community.DeriveInput, noNotes bool, ip string) (store.Project, error) {
	release, ok := s.com.CopySlot(u.ID)
	if !ok {
		return store.Project{}, copyQueued{}
	}
	defer release()
	// jig copia el proyecto con su historia, notas, enlaces y manifiestos (P6). Nace privado y sin verificar.
	p, err := s.com.Fork(dest, s.jd, in, noNotes, u.Handle)
	if q, busy := queuedIfBusy(err); busy {
		return p, q
	}
	var full *quota.Exceeded
	if errors.As(err, &full) {
		qe := accounts.AsQuotaError(full)
		accounts.QuotaRejected(dest, s.q, qe, audit.Event{IP: ip}.By(authz.ActorOf(u)))
		var ae *accounts.Error
		if full.Resource == quota.StorageMB && errors.As(qe, &ae) {
			if why := s.space.Explain(dest, org.ID, u.ID, int64(full.Add)<<20); why != "" {
				ae.Msg = why
			}
		}
		return p, qe
	}
	if err != nil {
		return p, err
	}
	s.accounts.ConfirmClosed(dest, p.JigdProject) // nace privado: si jig lo confirma ya, no se avisa de nada
	s.audit.Log(context.WithoutCancel(dest), audit.Event{OrgID: &org.ID, Action: "project.derive", ResourceKind: "project", ResourceID: p.ID.String(), Detail: map[string]any{"origin": ref.Project.ID.String(), "tx": in.OriginTx}, IP: ip}.By(authz.ActorOf(u)))
	return p, nil
}

// queueCopy pone la copia en la cola y devuelve la ruta donde se sigue.
func (s *Server) queueCopy(ctx context.Context, ref ProjectRef, in community.DeriveInput, noNotes bool, ip string, session []byte) (string, error) {
	if s.jobs == nil {
		return "", errString("No se puede copiar ahora mismo. Prueba otra vez en unos minutos.")
	}
	// Se anota el id de la sesión y no el hash de su token, que cambia al confirmar la identidad.
	open, err := s.q.GetSessionID(ctx, session)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", errString("Tu sesión se cerró. Entra y vuelve a pedir la copia.")
	}
	if err != nil {
		return "", err
	}
	res, err := s.jobs.Insert(ctx, jobs.CopyArgs{SessionID: open, By: in.By, Origin: in.Origin.ID, TargetOrg: in.Target.ID, Slug: in.Slug, Name: in.Name, OriginTx: in.OriginTx, NoNotes: noNotes, IP: ip}, nil)
	if err != nil {
		return "", err
	}
	if res.UniqueSkippedAsDuplicate {
		return "", errString("Ya tienes una copia en cola. Espera a que termine antes de pedir otra.")
	}
	return ref.Base() + "/derivar/" + strconv.FormatInt(res.Job.ID, 10), nil
}

// RunCopy hace una copia de la cola (jobs.Copier). Los permisos se miran otra vez: pudieron cambiar mientras esperaba.
func (s *Server) RunCopy(ctx context.Context, a jobs.CopyArgs) (jobs.CopyResult, *jobs.CopyWait, error) {
	refuse := func(why string) (jobs.CopyResult, *jobs.CopyWait, error) {
		return jobs.CopyResult{Error: why}, nil, nil
	}
	const gone = "Ya no puedes crear este derivado: cambió el proyecto de origen, el destino o tus permisos."
	all := rls.Maintenance(ctx, "derivar en cola: leer el origen, el destino y la cuenta que lo pidió")
	u, err := s.q.GetUser(all, a.By)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.DisabledAt.Valid {
		return refuse(gone)
	}
	if err != nil {
		return jobs.CopyResult{}, nil, err
	}
	p, err := s.q.GetProjectByID(all, a.Origin)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(gone)
	}
	if err != nil {
		return jobs.CopyResult{}, nil, err
	}
	from, err := s.q.GetOrg(all, p.OrgID)
	if err != nil {
		return jobs.CopyResult{}, nil, err
	}
	org, err := s.q.GetOrg(all, a.TargetOrg)
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(gone)
	}
	if err != nil {
		return jobs.CopyResult{}, nil, err
	}
	actor := authz.ActorOf(u)
	ctx = authz.WithActor(ctx, func() authz.Actor { return actor })
	if codeClosed(ctx) {
		return refuse(onboarding.CreationClosedMessage)
	}
	// Lo mismo que frena a quien pide desde el navegador: la sesión sigue abierta y «exigir SSO» la admite. El hash es el que
	// tiene ahora (confirmar la identidad lo cambia sin cerrarla).
	session, err := s.q.GetSessionTokenHash(all, store.GetSessionTokenHashParams{ID: a.SessionID, UserID: u.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse("Tu sesión se cerró mientras la copia esperaba. Entra y vuelve a pedirla.")
	}
	if err != nil {
		return jobs.CopyResult{}, nil, err
	}
	ctx = authz.WithSession(ctx, session)
	// Si la sesión nació de un SSO, la copia se pidió desde su organización y sigue recortada a ella.
	switch _, ss, err := s.ssoSession(ctx, session); {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return jobs.CopyResult{}, nil, err
	default:
		ss.Open = true
		ctx = authz.WithSSOSession(ctx, ss)
		u.IsInstanceAdmin = u.IsInstanceAdmin && !ss.Narrow
		actor = authz.ActorOf(u)
	}
	if s.auth.EnterpriseAdminOnly {
		ctx = authz.OnlyAdminEnterprise(ctx)
	}
	// Un archivado no se deriva, como en la petición inmediata (archivedRefuses). Y uno cuyo nombre en jig está en duda o suelto
	// puede ser hoy otro.
	if p.ArchivedAt.Valid || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
		return refuse(gone)
	}
	ref := ProjectRef{Org: from, Project: p}
	src, dest := rls.WithOrg(ctx, from.ID), rls.WithOrg(ctx, org.ID)
	for _, o := range []store.Organization{from, org} {
		if !o.RequireStrongAuth {
			continue
		}
		blocked, err := s.authz.StrongAuthBlocked(rls.WithOrg(ctx, o.ID), actor, o.ID)
		if err != nil {
			return jobs.CopyResult{}, nil, err
		}
		if blocked {
			return refuse(gone)
		}
	}
	if !s.canView(src, p, &u) || !s.canDerive(src, u, ref) || !s.authz.Can(dest, actor, authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		return refuse(gone)
	}
	list, err := s.jd.ProjectList(ctx)
	if q, busy := queuedIfBusy(err); busy {
		return jobs.CopyResult{}, &q.wait, nil
	}
	if err != nil {
		return jobs.CopyResult{}, nil, err
	}
	in := community.DeriveInput{Origin: p, Target: org, Slug: a.Slug, Name: a.Name, OriginTx: a.OriginTx, JigdProjects: list.Projects, By: u.ID}
	slug := strings.ToLower(strings.TrimSpace(in.Slug))
	in.JigdName = s.jigdName(org, slug)
	// Si jighub se reinició con esta copia a medias, su reserva sigue viva hasta que vence (reservas.TTL) y pedirla ya daría el
	// nombre por ocupado. Se espera: vencida, se recupera lo que jig haya copiado.
	mine, err := s.q.OwnCopyReservationLive(dest, store.OwnCopyReservationLiveParams{OrgID: org.ID, Slug: slug, JigdProject: in.JigdName, RequestedBy: &u.ID, OriginProjectID: &p.ID})
	if err != nil {
		return jobs.CopyResult{}, nil, err
	}
	if mine {
		return jobs.CopyResult{}, &jobs.CopyWait{}, nil
	}
	made, err := s.copyNow(dest, ref, u, org, in, a.NoNotes, a.IP)
	var je *jigd.Error
	var ae *accounts.Error
	var q copyQueued
	switch {
	case errors.As(err, &q):
		return jobs.CopyResult{}, &q.wait, nil
	case community.IsUser(err):
		return refuse(comErr(err).Error())
	case errors.As(err, &ae):
		return refuse(ae.Msg)
	case errors.As(err, &je):
		return refuse(copyError(err).Error())
	case err != nil:
		return jobs.CopyResult{}, nil, err
	}
	return jobs.CopyResult{URL: "/" + org.Slug + "/" + made.Slug}, nil, nil
}

// copyPoll vuelve a pedir el estado mientras la copia espera.
func copyPoll(vm CopyStateVM) templ.Attributes {
	if !vm.Waiting {
		return nil
	}
	return templ.Attributes{"hx-get": vm.Self, "hx-trigger": "every 3s", "hx-select": "#copia", "hx-swap": "morph:outerHTML", "hx-target": "this", "data-pausa-oculta": true}
}

// CopyStateVM es la página de una copia en cola.
type CopyStateVM struct {
	Page    Page
	Ref     ProjectRef
	Self    string
	Waiting bool
	Result  jobs.CopyResult
}

func (s *Server) copyState(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if u == nil || err != nil || s.jobs == nil {
		s.notFound(w, r)
		return
	}
	job, err := s.jobs.JobGet(r.Context(), id)
	if err != nil && !errors.Is(err, river.ErrNotFound) {
		slog.Error("derivar: no se pudo leer la copia en cola", "trabajo", id, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer la copia", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	var args jobs.CopyArgs
	// Solo la ve quien la pidió, y desde su origen.
	if err != nil || job.Kind != args.Kind() || json.Unmarshal(job.EncodedArgs, &args) != nil || args.By != u.ID || args.Origin != ref.Project.ID {
		s.notFound(w, r)
		return
	}
	vm := CopyStateVM{Ref: ref, Self: ref.Base() + "/derivar/" + r.PathValue("id")}
	switch job.State {
	case rivertype.JobStateCompleted:
		if json.Unmarshal(job.Output(), &vm.Result) != nil || vm.Result.URL == "" && vm.Result.Error == "" {
			vm.Result.Error = "No se sabe cómo acabó. Mira en Derivados."
		}
	case rivertype.JobStateCancelled, rivertype.JobStateDiscarded:
		vm.Result.Error = "No se pudo copiar el proyecto. Vuelve a pedirlo."
	default:
		vm.Waiting = true
	}
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Derivar", Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, Crumb{Label: "Derivar"})
	s.render(w, r, http.StatusOK, copyStateView(vm))
}
