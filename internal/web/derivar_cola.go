package web

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Derivar con turno: se copia al momento si se puede; si la persona ya tiene una copia en marcha o jig no admite más, la petición
// pasa a la cola (jobs.CopyArgs) y esta página cuenta cómo va. La petición web no espera.

// copyQueued es «ahora no, más tarde»: no hay turno o jig pide esperar (jobs.CopyWait).
type copyQueued struct{ wait jobs.CopyWait }

func (copyQueued) Error() string { return "la copia espera turno" } // idioma: no (lo lee la cola)

// queuedIfBusy convierte en copyQueued el fallo de jig tras el que una copia se repite.
func queuedIfBusy(err error) (copyQueued, bool) {
	after, unexplained, ok := jigd.CopyRetry(err)
	return copyQueued{jobs.CopyWait{After: after, Unexplained: unexplained}}, ok
}

// copyNow hace la copia si hay turno; copyQueued si hay que esperar. dest es el contexto de la organización destino.
func (s *Server) copyNow(dest context.Context, _ vbase.ProjectRef, u store.User, _ store.Organization, in community.DeriveInput, noNotes bool, ip string) (store.Project, error) {
	p, err := s.com.ForkNow(dest, s.jd, u, authz.ActorOf(u), in, noNotes, ip, s.forkHooks()) // derivados_api.go
	if errors.Is(err, community.ErrCopyTurn) {
		return p, copyQueued{}
	}
	if q, busy := queuedIfBusy(err); busy {
		return p, q
	}
	return p, err
}

// queueCopy pone la copia en la cola y devuelve la ruta donde se sigue.
func (s *Server) queueCopy(ctx context.Context, ref vbase.ProjectRef, in community.DeriveInput, noNotes bool, ip string, session []byte) (string, error) {
	if s.jobs == nil {
		return "", textos.EntregaAVisto(ctx, textos.EntregaAConTexto(errString(textos.EntregaBNoCopiarAhora.En(idioma.ES)), textos.EntregaBNoCopiarAhora))
	}
	// Se anota el id de la sesión y no el hash de su token, que cambia al confirmar la identidad.
	open, err := s.q.GetSessionID(ctx, session)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", textos.EntregaAVisto(ctx, textos.EntregaAConTexto(errString(textos.EntregaBSesionCerrada.En(idioma.ES)), textos.EntregaBSesionCerrada))
	}
	if err != nil {
		return "", err
	}
	res, err := s.jobs.Insert(ctx, jobs.CopyArgs{SessionID: open, By: in.By, Origin: in.Origin.ID, TargetOrg: in.Target.ID, Slug: in.Slug, Name: in.Name, OriginTx: in.OriginTx, NoNotes: noNotes, IP: ip}, nil)
	if err != nil {
		return "", err
	}
	if res.UniqueSkippedAsDuplicate {
		return "", textos.EntregaAVisto(ctx, textos.EntregaAConTexto(errString(textos.EntregaBYaEnCola.En(idioma.ES)), textos.EntregaBYaEnCola))
	}
	return ref.Base() + "/derivar/" + strconv.FormatInt(res.Job.ID, 10), nil
}

// RunCopy hace una copia de la cola (jobs.Copier). Los permisos se miran otra vez: pudieron cambiar mientras esperaba.
func (s *Server) RunCopy(ctx context.Context, a jobs.CopyArgs) (jobs.CopyResult, *jobs.CopyWait, error) {
	refuse := func(why string) (jobs.CopyResult, *jobs.CopyWait, error) {
		return jobs.CopyResult{Error: why}, nil, nil
	}
	gone := textos.EntregaBYaNoDerivas.En(idioma.ES)                                                    // se guarda con el trabajo; copyState lo traduce
	all := rls.Maintenance(ctx, "derivar en cola: leer el origen, el destino y la cuenta que lo pidió") // idioma: no (registro)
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
	if vbase.CodeClosed(ctx) {
		return refuse(onboarding.CreationClosedMessage)
	}
	// Lo mismo que frena a quien pide desde el navegador: la sesión sigue abierta y «exigir SSO» la admite. El hash es el que
	// tiene ahora (confirmar la identidad lo cambia sin cerrarla).
	session, err := s.q.GetSessionTokenHash(all, store.GetSessionTokenHashParams{ID: a.SessionID, UserID: u.ID})
	if errors.Is(err, pgx.ErrNoRows) {
		return refuse(textos.EntregaBSesionMientras.En(idioma.ES))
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
	ref := vbase.ProjectRef{Org: from, Project: p}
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
	slug := strings.TrimSpace(in.Slug)
	in.JigdName = s.jigdName(org, slug)
	// Si jighub se reinició con esta copia a medias, su reserva sigue viva hasta que vence (reservas.TTL) y pedirla ya daría el
	// nombre por ocupado. Se espera: vencida, se recupera lo que jig haya copiado.
	mine, err := s.q.OwnCopyReservationLive(dest, store.OwnCopyReservationLiveParams{OrgID: org.ID, Slug: slug, RequestedBy: &u.ID, OriginProjectID: &p.ID})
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
		return refuse(copyError(idioma.Con(ctx, "es"), err).Error()) // el resultado de la cola se guarda
	case err != nil:
		return jobs.CopyResult{}, nil, err
	}
	return jobs.CopyResult{URL: "/" + org.Slug + "/" + made.Slug}, nil, nil
}

func (s *Server) copyState(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if u == nil || err != nil || s.jobs == nil {
		s.notFound(w, r)
		return
	}
	job, err := s.jobs.JobGet(r.Context(), id)
	if err != nil && !errors.Is(err, river.ErrNotFound) {
		slog.Error("derivar: no se pudo leer la copia en cola", "trabajo", id, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.EntregaBCopiaNoLeida.T(r.Context()), textos.EntregaBFalloBase.T(r.Context()))
		return
	}
	var args jobs.CopyArgs
	// Solo la ve quien la pidió, y desde su origen.
	if err != nil || job.Kind != args.Kind() || json.Unmarshal(job.EncodedArgs, &args) != nil || args.By != u.ID || args.Origin != ref.Project.ID {
		s.notFound(w, r)
		return
	}
	vm := vbase.CopyStateVM{Ref: ref, Self: ref.Base() + "/derivar/" + r.PathValue("id")}
	switch job.State {
	case rivertype.JobStateCompleted:
		if json.Unmarshal(job.Output(), &vm.Result) != nil || vm.Result.URL == "" && vm.Result.Error == "" {
			vm.Result.Error = textos.EntregaBCopiaSinSaber.T(r.Context())
		}
		vm.Result.Error = jobs.Dicho(r.Context(), vm.Result.Error)
	case rivertype.JobStateCancelled, rivertype.JobStateDiscarded:
		vm.Result.Error = textos.EntregaBCopiaFallo.T(r.Context())
	default:
		vm.Waiting = true
	}
	vm.Result.Error = textos.EntregaBCopiaGuardada(r.Context(), vm.Result.Error)
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.EntregaBDerivar.T(r.Context()), vbase.Crumb{Label: textos.EntregaBComunidad.T(r.Context()), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.EntregaBDerivar.T(r.Context())})
	s.render(w, r, http.StatusOK, vcodigo.CopyStateView(vm))
}
