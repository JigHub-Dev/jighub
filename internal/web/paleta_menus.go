package web

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// `/paleta?solo=menus&en=org/proj&aqui=/ruta` es lo que ⌘K ofrece además de lo que ya pinta la cabecera: acciones y los
// ajustes de la cuenta, del proyecto en el que se está y de las organizaciones, por página y uno a uno. Se pide al abrirlo,
// así que las páginas no hacen ninguna consulta de más. Cada opción sale de la misma comprobación que pinta su menú o su
// botón; los ajustes sueltos son los del buscador de ajustes (vbase.BuscarEn…).

// paletteMaxOrgs es de cuántas organizaciones se ofrecen los ajustes.
const paletteMaxOrgs = 20

// menuItem es una opción; los nombres cortos son el contrato con la isla (islands/paleta.jsx).
type menuItem struct {
	T string `json:"t"`
	S string `json:"s,omitempty"`
	H string `json:"h"`
	I string `json:"i"`
	A string `json:"a,omitempty"` // otros nombres: el del otro idioma y sinónimos en los dos
	G string `json:"g,omitempty"` // el grupo en el otro idioma

	like    idioma.Texto // sinónimos, en los dos idiomas
	section string       // en la primera página de cada sección de ajustes, el nombre de la sección
	more    string       // en un ajuste suelto, los sinónimos que le da el buscador de ajustes
}

// menuAccess es lo que quien mira puede, ya comprobado: pintar los nombres no vuelve a preguntar nada.
type menuAccess struct {
	logged, newProject, newOrg bool
	base                       string // el proyecto en el que se está; "" si no hay
	newIssue, newProposal      bool
	settings                   *vbase.ProjectSettingsVM // nil: no puede entrar en sus ajustes
	orgs                       []vbase.OrgVM
}

func (s *Server) paletteMenus(w http.ResponseWriter, r *http.Request, u *store.User) {
	ctx := r.Context()
	other := idioma.ES
	if idioma.Actual(ctx) == idioma.ES {
		other = idioma.EN
	}
	twinCtx := idioma.Con(ctx, string(other))
	a := s.menuAccess(r, u, r.URL.Query().Get("en"), r.URL.Query().Get("aqui"))
	items, twin := menuItems(ctx, a), menuItems(twinCtx, a)
	for i := range items {
		it := &items[i]
		names := []string{it.section, it.like.En(idioma.EN), it.like.En(idioma.ES), it.more}
		if i < len(twin) {
			it.G = twin[i].S
			names = append(names, twin[i].T, twin[i].section)
		}
		it.A = strings.Join(strings.Fields(strings.Join(names, " ")), " ")
	}
	// Los nombres de la cabecera en el otro idioma: la página solo los lleva en el de quien mira.
	names := map[string]string{}
	for _, l := range ui.NavLabels() {
		mine, theirs := l.T(ctx), l.T(twinCtx)
		if mine != theirs && !strings.Contains(names[mine], theirs) {
			names[mine] = strings.TrimSpace(names[mine] + " " + theirs)
		}
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"d": items, "n": names})
}

func (s *Server) menuAccess(r *http.Request, u *store.User, en, at string) menuAccess {
	var a menuAccess
	if u == nil {
		return a
	}
	ctx := r.Context()
	a.logged = true
	a.newOrg = s.canCreateOrg(*u)
	a.newProject = !vbase.CodeClosed(ctx) && (a.newOrg || len(s.derivableOrgs(ctx, *u)) > 0)

	var orgs []store.Organization
	orgSlug, projSlug, _ := strings.Cut(en, "/")
	if projSlug != "" {
		if org, err := s.q.GetOrgBySlug(ctx, orgSlug); err == nil {
			pr, err := s.q.GetProject(rls.WithOrg(ctx, org.ID), store.GetProjectParams{OrgID: org.ID, Slug: projSlug})
			if err == nil && s.canView(rls.WithOrg(ctx, org.ID), pr, u) {
				orgs = append(orgs, org)
				if pr.JigdDoubtMs == nil {
					s.menuProject(r, u, vbase.ProjectRef{Org: org, Project: pr}, &a)
				}
			}
		}
	} else if rest, ok := strings.CutPrefix(at, "/orgs/"); ok {
		slug, _, _ := strings.Cut(rest, "/")
		if org, err := s.q.GetOrgBySlug(ctx, slug); err == nil {
			orgs = append(orgs, org)
		}
	}
	mine, err := s.q.ListOrgsForUser(ctx, u.ID)
	if err != nil {
		s.logErr(r, err)
	}
	for _, o := range mine {
		if !slices.ContainsFunc(orgs, func(x store.Organization) bool { return x.ID == o.ID }) {
			orgs = append(orgs, store.Organization{ID: o.ID, Slug: o.Slug, Name: o.Name, CreatedAt: o.CreatedAt})
		}
	}
	c := accounts.Caller{Actor: actorOf(u), IP: clientIP(r)}
	seen := map[uuid.UUID]bool{}
	for _, org := range orgs[:min(len(orgs), paletteMaxOrgs)] {
		octx := rls.WithOrg(ctx, org.ID)
		if seen[org.ID] || !s.authz.Can(octx, c.Actor, authz.OrgRead, authz.OrgRes(org.ID)) {
			continue
		}
		seen[org.ID] = true
		role, _ := s.authz.OrgRole(octx, c.Actor, org.ID)
		duties, err := s.q.ListMemberDuties(octx, store.ListMemberDutiesParams{OrgID: org.ID, UserID: u.ID})
		if err != nil {
			s.logErr(r, err) // sin cargos: se ofrece de menos
		}
		a.orgs = append(a.orgs, s.orgFlags(octx, c, org, role, "", duties))
	}
	return a
}

// menuProject rellena lo del proyecto en el que se está, que quien mira ya puede leer.
func (s *Server) menuProject(r *http.Request, u *store.User, ref vbase.ProjectRef, a *menuAccess) {
	p := ref.Project
	ctx := rls.WithOrg(r.Context(), p.OrgID)
	if blocked, _ := s.com.BlockedInProject(ctx, p.ID, *u); blocked {
		ctx = vbase.WithBlocked(ctx, p.ID)
	}
	a.base = ref.Base()
	open := !p.ArchivedAt.Valid
	a.newIssue = open && !p.IssuesOff && s.can(ctx, u, authz.ProjectComment, ref)
	a.newProposal = open && !vbase.CodeClosed(ctx) && s.can(ctx, u, authz.ProjectPropose, ref) &&
		!(p.JigdUnlinkedName == nil && s.jd.ReceiveOnly(ctx, p.JigdProject)) &&
		s.com.Gate(ctx, p, *u, community.ActPropose) == nil
	a.settings = s.navAjustes(r.WithContext(ctx), ref, u, "")
}

// menuItems pinta en el idioma de ctx lo que dice a. El orden y el número no cambian de un idioma a otro.
func menuItems(ctx context.Context, a menuAccess) []menuItem {
	out := []menuItem{}
	if !a.logged {
		return out
	}
	name := strings.TrimPrefix(a.base, "/")
	action := func(on bool, label, like idioma.Texto, where, href, icon string) {
		if on {
			s := textos.PaletaMenusAcciones.T(ctx)
			if where != "" {
				s += " · " + where
			}
			out = append(out, menuItem{T: label.T(ctx), S: s, H: href, I: icon, like: like})
		}
	}
	action(a.newIssue, textos.IssuesNNuevoIssue, textos.PaletaMenusComoIssue, name, a.base+"/issues/nuevo", "plus")
	action(a.newProposal, textos.RevisionPropuestasNuevaPropuesta, textos.PaletaMenusComoPropuesta, name, a.base+"/propuestas/nueva", "plus")
	action(a.newProject, textos.IssuesNNuevoProyecto, textos.PaletaMenusComoProyecto, "", "/nuevo", "plus")
	action(a.newOrg, textos.PaletaMenusNuevaOrg, textos.PaletaMenusComoOrg, "", "/orgs#org-nueva-t", "plus")
	action(true, textos.PaletaMenusPorRevisar, textos.PaletaMenusComoPorRevisar, "", "/propuestas", "git-compare")

	// pages son las páginas de unos ajustes y, detrás, cada ajuste suelto; patrocinio y discusiones no se ofrecen.
	offered := func(page string) bool { return page != "patrocinio" && page != "discusiones" }
	pages := func(sections []vbase.AjSeccion, found []vbase.AjHallazgo, where, icon string) {
		for _, sec := range sections {
			first := true
			for _, it := range slices.Concat(sec.Paginas, sec.Raras, sec.Peligro) {
				if !offered(it.Key) {
					continue
				}
				m := menuItem{T: it.Label, S: where + " · " + sec.Nombre, H: it.Href, I: icon}
				if first {
					m.section, first = sec.Nombre, false
				}
				out = append(out, m)
			}
		}
		for _, h := range found {
			if h.Suelto && offered(h.Pagina) {
				out = append(out, menuItem{T: h.Titulo, S: where + " · " + h.Donde, H: h.Href, I: icon, more: h.Mas})
			}
		}
	}
	pages(vbase.SeccionesCuenta(ctx, ""), vbase.BuscarEnCuenta(ctx, ""), textos.BarraAjustesCuenta.T(ctx), "sliders-horizontal")
	if a.settings != nil {
		pages(vbase.SeccionesProyecto(ctx, *a.settings), vbase.BuscarEnProyecto(ctx, *a.settings, ""), name+" · "+textos.ComunAjustes.T(ctx), "ajustes")
	}
	for _, vm := range a.orgs {
		sections := vbase.SeccionesOrg(ctx, vm)
		if len(sections) == 0 {
			continue
		}
		out = append(out, menuItem{T: textos.PaletaMenusAjustesOrg.T(ctx), S: vm.Org.Name, H: sections[0].Href(), I: "users"})
		pages(sections, vbase.BuscarEnOrg(ctx, vm, ""), vm.Org.Name+" · "+textos.ComunAjustes.T(ctx), "users")
	}
	return out
}
