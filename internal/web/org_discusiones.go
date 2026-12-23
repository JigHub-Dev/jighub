package web

// Discusiones de la organización (docs/COMUNIDAD-WEB.md). No hay otras discusiones: salen de un proyecto de la organización
// que elige un dueño, con sus permisos y su moderación. Quien no puede leer ese proyecto, o si las tiene apagadas, no ve
// enlace ni contenido, y /orgs/{org}/discusiones le responde como lo que no existe.
// Aparte, /orgs/{org}/todas-las-discusiones junta las de todos sus proyectos que quien mira puede leer
// (org_discusiones_todas.go).

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func init() {
	auditLabels[audit.OrgDiscussionsChanged] = "Cambió de dónde salen las discusiones de la organización"
}

func (s *Server) registerOrgDiscusiones(g *http.ServeMux) {
	g.HandleFunc("GET /orgs/{org}/discusiones", s.orgDiscussionsGo)
	g.HandleFunc("GET /orgs/{org}/todas-las-discusiones", s.textGate(s.orgAllDiscussions))
	g.HandleFunc("POST /orgs/{org}/presentacion/discusiones", s.acct(s.orgDiscussionsSave))
}

// OrgDiscussionsVM es lo que la página de una organización enseña de sus discusiones.
type OrgDiscussionsVM struct {
	Href        string // /orgs/{org}/discusiones
	Project     string // org/proyecto de donde salen
	ProjectHref string
	Rows        []OrgDiscussionRow // fijadas y anuncios recientes
}

// OrgDiscussionRow es una discusión fijada o un anuncio.
type OrgDiscussionRow struct {
	Title    string
	Href     string
	Category string
	Pinned   bool
	At       time.Time
}

// OrgDiscChoiceVM es la elección del proyecto de origen, en la presentación de la organización.
type OrgDiscChoiceVM struct {
	Action  string
	Current string // id del elegido; vacío si ninguno
	Options []PinOption
}

// orgWalled es strongAuthWall sin responder: la política de la organización no deja pasar a esta persona.
func (s *Server) orgWalled(ctx context.Context, org store.Organization, actor authz.Actor) bool {
	if actor.IsAnonymous() {
		return false
	}
	if org.RequireSso {
		if blocked, err := s.authz.SSOBlocked(ctx, actor, org.ID); err != nil || blocked {
			return true
		}
	}
	if org.SessionMaxHours > 0 {
		if blocked, err := s.authz.SessionTooOld(ctx, actor, org.ID); err != nil || blocked {
			return true
		}
	}
	if org.RequireStrongAuth {
		if blocked, err := s.authz.StrongAuthBlocked(ctx, actor, org.ID); err != nil || blocked {
			return true
		}
	}
	return false
}

// orgDiscussions es nil cuando quien mira no tiene nada que ver aquí.
func (s *Server) orgDiscussions(ctx context.Context, org store.Organization, viewer *store.User) *OrgDiscussionsVM {
	actor := actorOf(viewer)
	if s.orgWalled(ctx, org, actor) {
		return nil
	}
	p, ok := accounts.OrgDiscussionsProject(ctx, s.q, s.authz, org, actor)
	if !ok {
		return nil
	}
	ref := ProjectRef{Org: org, Project: p}
	vm := &OrgDiscussionsVM{Href: "/orgs/" + org.Slug + "/discusiones", Project: ui.FullName(org.Slug, p.Slug), ProjectHref: ref.Base()}
	rows, err := s.q.ListOrgDiscussionHighlights(rls.WithOrg(ctx, org.ID), p.ID)
	if err != nil {
		slog.ErrorContext(ctx, "discusiones de la organización: no se pudieron leer las fijadas", "error", err)
		return vm
	}
	for _, d := range rows {
		vm.Rows = append(vm.Rows, OrgDiscussionRow{Title: d.Title, Href: ref.Base() + "/discusiones/" + itoaC(int(d.Number)),
			Category: d.CategoryName, Pinned: d.Pinned, At: d.CreatedAt.Time})
	}
	return vm
}

// orgDiscussionsGo lleva a las discusiones del proyecto de origen.
func (s *Server) orgDiscussionsGo(w http.ResponseWriter, r *http.Request) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	var up *store.User
	if u, logged := s.currentUser(r); logged {
		up = &u
	}
	if s.strongAuthWall(w, r, org, actorOf(up)) {
		return
	}
	p, ok := accounts.OrgDiscussionsProject(r.Context(), s.q, s.authz, org, actorOf(up))
	if !ok {
		s.notFound(w, r)
		return
	}
	to := ProjectRef{Org: org, Project: p}.Base() + "/discusiones"
	if r.URL.RawQuery != "" {
		to += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// orgDiscussionsChoice arma la elección; nil para quien no es dueño.
func (s *Server) orgDiscussionsChoice(r *http.Request, org store.Organization) *OrgDiscChoiceVM {
	u, logged := s.currentUser(r)
	if !logged {
		return nil
	}
	ctx := rls.WithOrg(r.Context(), org.ID)
	actor := authz.ActorOf(u)
	if !s.authz.Can(ctx, actor, authz.OrgSettings, authz.OrgRes(org.ID)) || s.orgWalled(ctx, org, actor) {
		return nil
	}
	vm := &OrgDiscChoiceVM{Action: "/orgs/" + org.Slug + "/presentacion/discusiones"}
	if row, err := s.q.GetOrgDiscussions(ctx, org.ID); err == nil {
		vm.Current = row.ProjectID.String()
	}
	projects, err := s.q.ListProjects(ctx, org.ID)
	if err != nil {
		slog.ErrorContext(ctx, "discusiones de la organización: no se pudieron leer los proyectos", "error", err)
		return nil // sin la lista, guardar el formulario quitaría la elección
	}
	for _, p := range projects {
		current := p.ID.String() == vm.Current
		if p.ArchivedAt.Valid || p.JigdDoubtMs != nil || !p.DiscussionsOn && !current {
			continue
		}
		title := ui.FullName(org.Slug, p.Slug)
		if !p.DiscussionsOn {
			title += " (discusiones apagadas)"
		}
		vm.Options = append(vm.Options, PinOption{ID: p.ID.String(), Title: title})
	}
	return vm
}

func (s *Server) orgDiscussionsSave(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrg(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	// El permiso lo decide la operación: a quien no puede cambiarlo no se le manda a una pantalla que tampoco puede ver.
	to := "/" + org.Slug
	if s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		to = "/orgs/" + org.Slug + "/presentacion"
	}
	var project *uuid.UUID
	if v := formVal(r, "proyecto"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			s.finish(w, r, to, &accounts.Error{Kind: accounts.KindInvalid, Msg: "Ese proyecto no es de la organización."}, "")
			return
		}
		project = &id
	}
	msg := "Las discusiones de la organización salen ahora de ese proyecto."
	if project == nil {
		msg = "La organización ya no muestra discusiones."
	}
	s.finish(w, r, to, s.accounts.SetOrgDiscussions(r.Context(), c, org, project), msg)
}
