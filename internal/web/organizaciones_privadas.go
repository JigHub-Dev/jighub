package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Organización pública o privada (docs/DECISIONES.md, 2026-12-21). Se elige al crearla y se cambia en su página de presentación;
// si va a ser privada y todavía tiene algo público, se muestra la lista de lo que hay que resolver antes.

// Las dos frases que dicen qué implica cada una, las mismas al crear y al cambiar.
const (
	orgPrivateHint = "Solo la ven sus miembros. No puede tener nada público (proyectos, tableros, patrocinio ni colecciones) y sus agentes solo actúan dentro de ella."
	orgPublicHint  = "Cualquiera ve su página, también sin cuenta. Puede tener proyectos y tableros públicos y patrocinio, y sus agentes pueden participar fuera."
)

// orgPrivateChoice lee la elección de un formulario: privada salvo que se pida «publica».
func orgPrivateChoice(r *http.Request) bool { return r.PostFormValue("visibilidad") != "publica" }

// OrgVisibilityVM es el control de la página de presentación.
type OrgVisibilityVM struct {
	Action   string
	Private  bool
	Blockers []OrgBlockerGroup // lo que impide hacerla privada
	Back     string            // adónde volver al hacerla pública
}

// visSwitchLink pone en la opción el enlace al interruptor, solo a quien puede cambiarlo.
func (s *Server) visSwitchLink(ctx context.Context, v *VisOpt, u store.User, org store.Organization, back string) {
	if s.authz.Can(ctx, authz.ActorOf(u), authz.OrgSettings, authz.OrgRes(org.ID)) {
		v.Link = "/orgs/" + org.Slug + "/presentacion?volver=" + url.QueryEscape(back) + "#ov-t"
		v.LinkText = "Hacer pública " + org.Name
	}
}

// visBack acepta como vuelta solo los ajustes de un proyecto de la organización o el formulario de proyecto nuevo.
func visBack(raw, org string) string {
	if raw == "/nuevo?org="+org || strings.HasPrefix(raw, "/"+org+"/") && strings.HasSuffix(raw, "/ajustes") {
		return raw
	}
	return ""
}

// OrgBlockerGroup es una clase de cosas públicas que hay que resolver antes.
type OrgBlockerGroup struct {
	Title string
	Items []OrgBlockerVM
}

// OrgBlockerVM es una cosa pública que hay que resolver antes.
type OrgBlockerVM struct{ Label, Href string }

func orgVisibility(org store.Organization, left accounts.PublicThings) *OrgVisibilityVM {
	v := &OrgVisibilityVM{Action: "/orgs/" + org.Slug + "/visibilidad", Private: org.Private}
	group := func(title string, items []OrgBlockerVM) {
		if len(items) > 0 {
			v.Blockers = append(v.Blockers, OrgBlockerGroup{Title: title, Items: items})
		}
	}
	var projects, boards, sponsor, collections, agents []OrgBlockerVM
	for _, p := range left.Projects {
		projects = append(projects, OrgBlockerVM{Label: org.Slug + "/" + p.Slug, Href: "/" + org.Slug + "/" + p.Slug + "/ajustes"})
	}
	for _, b := range left.Boards {
		n := strconv.Itoa(int(b.Number))
		boards = append(boards, OrgBlockerVM{Label: "#" + n + " " + b.Title, Href: "/" + org.Slug + "/tableros/" + n + "/ajustes"})
	}
	if left.Sponsor {
		sponsor = []OrgBlockerVM{{Label: "Desactivar la página de patrocinio", Href: "/orgs/" + org.Slug + "/patrocinio"}}
	}
	for _, c := range left.Collections {
		collections = append(collections, OrgBlockerVM{Label: c.Title, Href: "/colecciones/" + c.Slug + "/editar"})
	}
	for _, a := range left.Agents {
		agents = append(agents, OrgBlockerVM{Label: "@" + a.Handle, Href: "/u/" + a.Handle})
	}
	group("Proyectos públicos", projects)
	group("Tableros públicos", boards)
	group("Patrocinio activo", sponsor)
	group("Colecciones en Explorar", collections)
	group("Agentes con perfil público", agents)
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
	if !private && t.home.Private && !s.requireConfirmed(w, r, u) {
		return
	}
	left, err := s.accounts.SetOrgPrivate(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: clientIP(r)}, *t.home, private)
	if err == nil && !left.Empty() {
		t.blocked = left
		s.profileEditForm(w, r, u, t)
		return
	}
	msg, to := "La organización ahora es pública.", "/orgs/"+t.handle+"/presentacion"
	if private {
		msg = "La organización ahora es privada."
	} else if back := visBack(formVal(r, "volver"), t.handle); back != "" {
		to = back
		if err == nil {
			msg += " Ya puedes elegir «Público»."
		}
	}
	s.finish(w, r, to, err, msg)
}

// orgVisibilityOf arma el control con la organización recién leída.
func (s *Server) orgVisibilityOf(r *http.Request, orgID uuid.UUID, left accounts.PublicThings) *OrgVisibilityVM {
	org, err := s.q.GetOrg(r.Context(), orgID)
	if err != nil {
		return nil
	}
	v := orgVisibility(org, left)
	v.Back = visBack(r.URL.Query().Get("volver"), org.Slug)
	return v
}
