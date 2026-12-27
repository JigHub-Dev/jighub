package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/db"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/onboarding"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) registerDerivados(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/derivados", s.project(s.forksPage))
	p.HandleFunc("GET /{org}/{proj}/derivar", s.project(s.openingProject(s.growing(s.forkForm))))
	p.HandleFunc("POST /{org}/{proj}/derivar", s.project(s.openingProject(s.growing(s.forkPost))))
	p.HandleFunc("GET /{org}/{proj}/derivar/{id}", s.project(s.copyState))
	p.HandleFunc("GET /{org}/{proj}/traer", s.project(s.openingProject(s.pullForm)))
	p.HandleFunc("POST /{org}/{proj}/traer", s.project(s.openingProject(s.growing(s.writer(authz.ProjectLand, s.pullPost)))))
}

func (s *Server) forksPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := vcodigo.ForksVM{Ref: ref}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.RevisionCompararDerivadosTitulo.T(ctx), vbase.Crumb{Label: textos.RevisionCompararDerivadosComunidad.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.RevisionCompararDerivadosTitulo.T(ctx)})
	vm.Origin = s.socialFor(ctx, ref, u, 0).Origin
	var viewer uuid.UUID
	if u != nil {
		viewer = u.ID
	}
	rows, err := s.com.ForksAcross(ctx, ref.Project.ID, viewer)
	if err != nil {
		s.forksUnread(w, r, err)
		return
	}
	ids, orgs, err := s.readableForks(ctx, rows, u)
	if err != nil {
		s.forksUnread(w, r, err)
		return
	}
	vm.Total = len(ids)
	// Las tarjetas son de los que ya pasaron authz, cada uno en su organización.
	cards, err := s.com.CardsOf(rls.Maintenance(ctx, "derivados: tarjetas de los que quien mira puede ver"), ids) // idioma: no
	if err != nil {
		s.forksUnread(w, r, err)
		return
	}
	vm.Forks = cardVMs(cards)
	s.forkNetwork(rls.WithOrgs(ctx, append(orgs, ref.Project.OrgID)...), &vm, cards, rows, ref.Project)
	vm.CanDerive = u != nil && vbase.Derivable(ref.Project) && s.canDerive(ctx, *u, ref)
	s.render(w, r, http.StatusOK, vcodigo.ForksPageView(vm))
}

// readableForks son los derivados de rows que u puede leer, en el orden en que vienen, y las organizaciones donde están. Se
// decide de una vez para todos, sin preguntar uno por uno.
func (s *Server) readableForks(ctx context.Context, rows []store.ListForksAcrossOrgsRow, u *store.User) (ids, orgs []uuid.UUID, err error) {
	all := make([]uuid.UUID, len(rows))
	for i, f := range rows {
		all[i] = f.ID
		if !slices.Contains(orgs, f.OrgID) {
			orgs = append(orgs, f.OrgID)
		}
	}
	if len(all) == 0 {
		return nil, nil, nil
	}
	readable, err := s.authz.ReadableAmong(rls.WithOrgs(ctx, orgs...), actorOf(u), all)
	if err != nil {
		return nil, nil, err
	}
	may := map[uuid.UUID]bool{}
	for _, p := range readable {
		may[p.ID] = true
	}
	orgs = nil
	for _, f := range rows {
		if !may[f.ID] {
			continue
		}
		ids = append(ids, f.ID)
		if !slices.Contains(orgs, f.OrgID) {
			orgs = append(orgs, f.OrgID)
		}
	}
	return ids, orgs, nil
}

// forksUnread: sin la lista no se pinta la página, que diría que no hay derivados.
func (s *Server) forksUnread(w http.ResponseWriter, r *http.Request, err error) {
	s.logErr(r, err)
	s.fail(w, r, http.StatusInternalServerError, textos.RevisionCompararDerivadosNoLeimos.T(r.Context()), textos.RevisionCompararDerivadosRecarga.T(r.Context()))
}

// forkNetwork dice en cada tarjeta cuántos cambios del original le faltan a ese derivado. cards ya pasaron authz y van en el
// orden de vm.Forks. ctx ve las organizaciones de todos y la del original: así lo de cada uno cabe en una ida. Si algo falla,
// la lista sale sin la frase.
func (s *Server) forkNetwork(ctx context.Context, vm *vcodigo.ForksVM, cards []community.Card, rows []store.ListForksAcrossOrgsRow, origin store.Project) {
	if len(cards) == 0 || s.props == nil {
		return
	}
	lr, err := s.jd.Log(ctx, origin.JigdProject, 0, 0, 1)
	if err != nil {
		slog.WarnContext(ctx, "derivados: no se pudo leer la punta del original", "proyecto", origin.ID, "error", err)
		return
	}
	byID := map[uuid.UUID]store.ListForksAcrossOrgsRow{}
	for _, f := range rows {
		byID[f.ID] = f
	}
	var reads []func(context.Context) error
	for i, c := range cards[:min(len(cards), proposals.NetworkMax)] {
		f, ok := byID[c.Project.ID]
		if !ok {
			continue
		}
		fork := store.Project{ID: f.ID, OrgID: f.OrgID, OriginTx: f.OriginTx, Visibility: f.Visibility}
		reads = append(reads, func(ctx context.Context) error {
			n, known, err := s.props.Behind(ctx, fork, origin, lr.Tip)
			if err != nil {
				slog.WarnContext(ctx, "derivados: no se pudo saber si uno está al día", "proyecto", f.ID, "error", err)
				return nil
			}
			if !known {
				return nil
			}
			if n == 0 {
				vm.UpToDate++
			}
			vm.Forks[i].Upstream = upstreamText(ctx, n)
			return nil
		})
	}
	_ = db.Juntas(ctx, reads...)
}

func upstreamText(ctx context.Context, behind int) string {
	if behind == 0 {
		return textos.RevisionCompararDerivadosAlDia.T(ctx)
	}
	return textos.RevisionCompararDerivadosFaltan.T(ctx, behind)
}

// canViewThere y canWriteThere deciden con los permisos de la organización del proyecto, sea cual sea la de la petición: en
// la nube la RLS la fija a la de la dirección y un derivado y su original suelen estar en dos.
func (s *Server) canViewThere(ctx context.Context, p store.Project, u *store.User) bool {
	return s.canView(rls.WithOrg(ctx, p.OrgID), p, u)
}

func (s *Server) canWriteThere(ctx context.Context, p store.Project, u *store.User) bool {
	return u != nil && s.can(rls.WithOrg(ctx, p.OrgID), u, authz.ProjectLand, vbase.ProjectRef{Project: p})
}

// visibleOrigin es el original de p si quien mira puede verlo; si no (o no existe), nil: las dos cosas se responden igual.
func (s *Server) visibleOrigin(ctx context.Context, p store.Project, u *store.User) (*store.Project, *store.Organization) {
	o, org, err := s.com.Origin(ctx, p)
	if err != nil || o == nil || !s.canViewThere(ctx, *o, u) {
		return nil, nil
	}
	return o, org
}

// proposeOriginHref es «proponer al original» para quien escribe en el derivado ref, que ya sabe que ve su original o; vacío si
// no hay desde dónde o hacia dónde proponer.
func (s *Server) proposeOriginHref(ctx context.Context, ref vbase.ProjectRef, u *store.User, o store.Project, org store.Organization) string {
	p := ref.Project
	if p.ArchivedAt.Valid || o.ArchivedAt.Valid || !s.canWriteThere(ctx, p, u) || s.jd.ReceiveOnly(ctx, o.JigdProject) {
		return ""
	}
	return vbase.ProjectRef{Org: org, Project: o}.Base() + "/propuestas/nueva?derivado=" + url.QueryEscape(ref.Org.Slug+"/"+p.Slug)
}

// derivableOrgs son las organizaciones donde u puede dejar un derivado. Lo que no es público no sale de la suya.
func (s *Server) derivableOrgs(ctx context.Context, u store.User) []store.Organization {
	s.ensureSpace(ctx, u)
	var out []store.Organization
	// Solo donde la cuenta es miembro, también si administra la instalación: crear lo pide siempre, y preguntar por cada
	// organización del sitio costaba segundos por página.
	mine, err := s.q.ListMemberOrgs(rls.Maintenance(ctx, "crear y derivar: las organizaciones de la cuenta"), u.ID) // idioma: no
	if err != nil {
		slog.ErrorContext(ctx, "no se pudieron leer las organizaciones de la cuenta", "usuario", u.Handle, "error", err)
		return nil
	}
	actor := authz.ActorOf(u)
	for _, o := range mine {
		// Cada organización se mira con su propio contexto: con el del origen la RLS oculta las demás membresías.
		if s.authz.Can(rls.WithOrg(ctx, o.ID), actor, authz.OrgProjectCreate, authz.OrgRes(o.ID)) {
			out = append(out, o)
		}
	}
	return out
}

func (s *Server) canDerive(ctx context.Context, u store.User, ref vbase.ProjectRef) bool {
	return s.can(ctx, &u, community.DeriveAction(ref.Project), ref)
}

func (s *Server) forkForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	if !s.canDerive(ctx, *u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.RevisionCompararDerivadosPideEscritura.T(ctx), textos.RevisionCompararDerivadosPideselo.T(ctx))
		return
	}
	orgs := s.orgChoices(ctx, *u, "")
	if ref.Project.Visibility != authz.VisPublic {
		orgs = slices.DeleteFunc(orgs, func(o vbase.OrgChoice) bool { return o.Slug != ref.Org.Slug })
	}
	vm := vcodigo.ForkFormVM{Ref: ref, Orgs: orgs, Slug: ref.Project.Slug, Name: ref.Project.Name}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.RevisionCompararDerivadosDerivar.T(ctx), vbase.Crumb{Label: textos.RevisionCompararDerivadosComunidad.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.RevisionCompararDerivadosDerivar.T(ctx)})
	// En la organización del original su nombre ya está ocupado: se propone otro.
	if sel := slices.IndexFunc(orgs, func(o vbase.OrgChoice) bool { return o.Selected }); len(orgs) > 0 && orgs[max(sel, 0)].Slug == ref.Org.Slug {
		vm.Slug = ref.Project.Slug + "-" + u.Handle
	}
	if len(orgs) == 0 && ref.Project.Visibility == authz.VisPublic {
		how := " " + textos.RevisionCompararDerivadosProponer.T(ctx)
		if vbase.ReceiveOnly(r.Context()) {
			how = " " + authz.ReceiveOnlyProposalPhrase
		}
		vm.NoPlace = strings.TrimSpace(how) + " " + vbase.NoPlaceToCreateIn(ctx, u.Handle, s.canCreateOrg(*u)) // primero lo que sí puede hacer
	}
	s.render(w, r, http.StatusOK, vcodigo.ForkFormView(vm))
}

func (s *Server) forkPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	to := ref.Base() + "/derivar"
	if !s.formOrFail(w, r) {
		return
	}
	if !s.canDerive(ctx, *u, ref) {
		s.fail(w, r, http.StatusForbidden, textos.RevisionCompararDerivadosPideEscritura.T(ctx), textos.RevisionCompararDerivadosPideselo.T(ctx))
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, formVal(r, "org"))
	// El origen se leyó arriba con su contexto; lo del destino (permisos, cuota, alta, auditoría) va con el suyo.
	dest := rls.WithOrg(ctx, org.ID)
	if err != nil || !s.authz.Can(dest, authz.ActorOf(*u), authz.OrgProjectCreate, authz.OrgRes(org.ID)) {
		s.finish(w, r, to, errString(textos.RevisionCompararDerivadosNoPuedesCrear.T(ctx)), "")
		return
	}
	var tx int64
	if v := strings.TrimPrefix(formVal(r, "corte"), "@"); v != "" {
		if tx, err = strconv.ParseInt(v, 10, 64); err != nil || tx < 1 {
			s.finish(w, r, to, errString(textos.RevisionCompararDerivadosCorte.T(ctx)), "")
			return
		}
	}
	list, err := s.jd.ProjectList(ctx)
	if _, busy := queuedIfBusy(err); err != nil && !busy {
		s.finish(w, r, to, copyError(ctx, err), "")
		return
	}
	in := community.DeriveInput{Origin: ref.Project, Target: org, Slug: formVal(r, "nombre"), Name: formVal(r, "titulo"), OriginTx: tx, JigdProjects: list.Projects, By: u.ID}
	in.JigdName = s.jigdName(org, strings.ToLower(strings.TrimSpace(in.Slug)))
	noNotes := r.PostFormValue("sin_notas") == "on"
	p, err := s.copyNow(dest, ref, *u, org, in, noNotes, clientIP(r))
	var ae *accounts.Error
	var q copyQueued
	switch {
	case errors.As(err, &q):
		at, err := s.queueCopy(ctx, ref, in, noNotes, clientIP(r), auth.SessionHash(sessionToken(r)))
		if err != nil {
			s.finish(w, r, to, err, "")
			return
		}
		http.Redirect(w, r, at, http.StatusSeeOther)
	case errors.As(err, &ae):
		s.finish(w, r, to, ae, "")
	case community.IsUser(err):
		s.finish(w, r, to, comErr(err), "")
	case err != nil:
		s.finish(w, r, to, copyError(ctx, err), "")
	default:
		s.finish(w, r, "/"+org.Slug+"/"+p.Slug+"/primeros-pasos", nil, textos.RevisionCompararDerivadosCreado.T(ctx))
	}
}

// jigdName es el nombre en jig de un proyecto `slug` de la organización.
func (s *Server) jigdName(org store.Organization, slug string) string {
	return onboarding.JigdName(s.cfg.Mode == config.ModeCloud, org.Slug, slug)
}

// copyError traduce lo que jig contesta a `project_copy` en un mensaje que la persona entiende.
func copyError(ctx context.Context, err error) error {
	var je *jigd.Error
	switch {
	case errors.Is(err, espacio.ErrUnmeasured):
		return errString(textos.RevisionCompararDerivadosSinEspacio.T(ctx))
	case errors.As(err, &je):
		return errString(textos.RevisionCompararDerivadosNoCopio.T(ctx, jigd.Plain(err)))
	}
	return err
}
