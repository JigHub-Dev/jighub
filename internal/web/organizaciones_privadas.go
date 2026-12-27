package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// Organización pública o privada (docs/DECISIONES.md, 2026-12-21). Se elige al crearla y se cambia en su página de visibilidad;
// si va a ser privada y todavía tiene algo público, se muestra la lista de lo que hay que resolver antes.

// orgPrivateChoice lee la elección de un formulario: privada salvo que se pida «publica».
func orgPrivateChoice(r *http.Request) bool { return r.PostFormValue("visibilidad") != "publica" }

// visSwitchLink pone en la opción el enlace al interruptor, solo a quien puede cambiarlo.
func (s *Server) visSwitchLink(ctx context.Context, v *vbase.VisOpt, u store.User, org store.Organization, back string) {
	if s.authz.Can(ctx, authz.ActorOf(u), authz.OrgSettings, authz.OrgRes(org.ID)) {
		v.Link = "/orgs/" + org.Slug + "/visibilidad?volver=" + url.QueryEscape(back) + "#ov-t"
		v.LinkText = textos.OrgEHacerPublica.T(ctx, org.Name)
	}
}

// visBack acepta como vuelta solo la página de acceso de un proyecto de la organización o el formulario de proyecto nuevo.
func visBack(raw, org string) string {
	if raw == "/nuevo?org="+org || strings.HasPrefix(raw, "/"+org+"/") && strings.HasSuffix(raw, "/ajustes/acceso") {
		return raw
	}
	return ""
}

func orgVisibility(ctx context.Context, org store.Organization, left accounts.PublicThings) *vbase.OrgVisibilityVM {
	v := &vbase.OrgVisibilityVM{Action: "/orgs/" + org.Slug + "/visibilidad", Private: org.Private}
	group := func(title string, items []vbase.OrgBlockerVM) {
		if len(items) > 0 {
			v.Blockers = append(v.Blockers, vbase.OrgBlockerGroup{Title: title, Items: items})
		}
	}
	var projects, sponsor, collections, agents []vbase.OrgBlockerVM
	for _, p := range left.Projects {
		projects = append(projects, vbase.OrgBlockerVM{Label: org.Slug + "/" + p.Slug, Href: "/" + org.Slug + "/" + p.Slug + "/ajustes/acceso#vis-t"})
	}
	if left.Sponsor {
		sponsor = []vbase.OrgBlockerVM{{Label: textos.OrgEDesactivarPatrocinio.T(ctx), Href: "/orgs/" + org.Slug + "/patrocinio"}}
	}
	for _, c := range left.Collections {
		collections = append(collections, vbase.OrgBlockerVM{Label: c.Title, Href: "/colecciones/" + c.Slug + "/editar"})
	}
	for _, a := range left.Agents {
		agents = append(agents, vbase.OrgBlockerVM{Label: "@" + a.Handle, Href: "/u/" + a.Handle})
	}
	group(textos.OrgEProyectosPublicos.T(ctx), projects)
	group(textos.OrgEPatrocinioActivo.T(ctx), sponsor)
	group(textos.OrgEColeccionesExplorar.T(ctx), collections)
	group(textos.OrgEAgentesPerfilPublico.T(ctx), agents)
	return v
}

func (s *Server) orgVisibilityPost(w http.ResponseWriter, r *http.Request, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	t, ok := s.orgTarget(ctx, u, r.PathValue("org"))
	if !ok {
		s.presentationOrg(false)(w, r, u) // el mismo 404 o 403 que la página
		return
	}
	private := orgPrivateChoice(r)
	left, err := s.accounts.SetOrgPrivate(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}, *t.home, private)
	if err == nil && !left.Empty() {
		s.orgVisibilityRender(w, r, u, t, left)
		return
	}
	msg, to := textos.OrgEAhoraPublica.T(ctx), "/orgs/"+t.handle+"/visibilidad"
	if private {
		msg = textos.OrgEAhoraPrivada.T(ctx)
	} else if back := visBack(formVal(r, "volver"), t.handle); back != "" {
		to = back
		if err == nil {
			msg += textos.OrgEYaPuedesElegir.T(ctx)
		}
	}
	s.finish(w, r, to, err, msg)
}

// orgVisibilityPage deja entrar a los mismos que la presentación.
func (s *Server) orgVisibilityPage(w http.ResponseWriter, r *http.Request, u store.User) {
	t, ok := s.orgTarget(r.Context(), u, r.PathValue("org"))
	if !ok {
		s.presentationOrg(false)(w, r, u) // el mismo 404 o 403
		return
	}
	s.orgVisibilityRender(w, r, u, t, accounts.PublicThings{})
}

func (s *Server) orgVisibilityRender(w http.ResponseWriter, r *http.Request, u store.User, t *presTarget, left accounts.PublicThings) {
	ctx := r.Context()
	v := s.orgVisibilityOf(r, t.home.ID, left)
	if v == nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaNoCargada.T(ctx), textos.CuentasEmpresaFalloNuestro.T(ctx))
		return
	}
	c := accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}
	role, _ := s.authz.OrgRole(ctx, c.Actor, t.home.ID)
	vm := s.orgBase(w, r, u, c, *t.home, role, "visibilidad", textos.CuentasEntrarVisibilidad.T(ctx))
	s.render(w, r, http.StatusOK, vcomunidad.OrgVisibilityPage(vm, *v))
}

// orgVisibilityOf arma el control con la organización recién leída.
func (s *Server) orgVisibilityOf(r *http.Request, orgID uuid.UUID, left accounts.PublicThings) *vbase.OrgVisibilityVM {
	org, err := s.q.GetOrg(r.Context(), orgID)
	if err != nil {
		return nil
	}
	v := orgVisibility(r.Context(), org, left)
	v.Back = visBack(r.URL.Query().Get("volver"), org.Slug)
	return v
}
