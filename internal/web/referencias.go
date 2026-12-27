package web

// Referencias automáticas (docs/diseno/referencias-automaticas.md): la pestaña «Referencias» de los ajustes de un proyecto, la
// de la organización (dueños) y lo que las pinta fuera del markdown de una conversación (motivos y títulos).

import (
	"context"
	"maps"
	"net/http"
	"strings"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/md"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/ajustes/referencias", s.project(s.autolinksPage))
		p.HandleFunc("POST /{org}/{proj}/ajustes/referencias", s.project(s.autolinkAdd))
		p.HandleFunc("POST /{org}/{proj}/ajustes/referencias/{id}/editar", s.project(s.autolinkEdit))
		p.HandleFunc("POST /{org}/{proj}/ajustes/referencias/{id}/quitar", s.project(s.autolinkRemove))
		const b = "/orgs/{org}/referencias"
		g.HandleFunc("GET "+b, s.acct(s.orgAutolinks))
		g.HandleFunc("POST "+b, s.acct(s.orgAutolinkAdd))
		g.HandleFunc("POST "+b+"/{id}/editar", s.acct(s.orgAutolinkEdit))
		g.HandleFunc("POST "+b+"/{id}/quitar", s.acct(s.orgAutolinkRemove))
	})
	issuesImportarAudit(audit.ProjectAutolinkAdded, textos.IssuesIRefAudAnadida)
	issuesImportarAudit(audit.ProjectAutolinkRemoved, textos.IssuesIRefAudQuitada)
	issuesImportarAudit(audit.ProjectAutolinkChanged, textos.IssuesIRefAudCambiada)
	issuesImportarAudit(audit.OrgAutolinkAdded, textos.IssuesIRefAudOrgAnadida)
	issuesImportarAudit(audit.OrgAutolinkChanged, textos.IssuesIRefAudOrgCambiada)
	issuesImportarAudit(audit.OrgAutolinkRemoved, textos.IssuesIRefAudOrgQuitada)
}

// refsBeside son las referencias de un título o motivo que ya es un enlace, para ponerlas junto a él (nunca dentro); nil si no
// tiene ninguna.
func refsBeside(text string, rules []md.Autolink) templ.Component {
	links := md.AutolinkRefs(text, rules)
	if links == "" {
		return nil
	}
	return templ.Raw(`<span class="refs">` + links + `</span>`)
}

// listRefs son las referencias de una lista que cruza proyectos: las reglas de cada uno se leen una vez, y solo si algún texto
// suyo lleva un número.
type listRefs struct {
	s     *Server
	ctx   context.Context
	rules map[uuid.UUID][]md.Autolink
}

func (s *Server) listRefs(ctx context.Context) *listRefs {
	return &listRefs{s: s, ctx: ctx, rules: map[uuid.UUID][]md.Autolink{}}
}

// load lee de una vez las reglas de los proyectos de las n filas que las van a pedir a beside; row da la fila i.
func (l *listRefs) load(n int, row func(i int) (store.Project, string)) {
	var ids, orgs []uuid.UUID
	seen := map[uuid.UUID]bool{}
	for i := range n {
		p, text := row(i)
		if _, known := l.rules[p.ID]; known || seen[p.ID] || p.ID == uuid.Nil || !citesNumber(text) {
			continue
		}
		seen[p.ID] = true
		ids, orgs = append(ids, p.ID), append(orgs, p.OrgID)
	}
	if len(ids) < 2 { // uno solo lo lee beside
		return
	}
	maps.Copy(l.rules, l.s.conv.AutolinksAmong(rls.WithOrgs(l.ctx, orgs...), ids))
}

func citesNumber(text string) bool { return strings.ContainsAny(text, "0123456789") }

func (l *listRefs) beside(p store.Project, text string) templ.Component {
	if !citesNumber(text) {
		return nil
	}
	rules, known := l.rules[p.ID]
	if !known {
		rules = l.s.conv.Autolinks(rls.WithOrg(l.ctx, p.OrgID), p.ID)
		l.rules[p.ID] = rules
	}
	return refsBeside(text, rules)
}

func (s *Server) autolinksPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "referencias", textos.IssuesIRefPestana.T(r.Context()))
	if !ok {
		return
	}
	items, err := s.accounts.ProjectAutolinks(r.Context(), c, ref.Project)
	var inherited []store.ListOrgAutolinksRow
	if err == nil && base.OrgRole != authz.RoleNone { // quien no es de la organización no ve su lista
		inherited, err = s.q.ListOrgAutolinks(r.Context(), ref.Project.OrgID)
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIRefNoLeer.T(r.Context()), textos.IssuesIRefNoCambio.T(r.Context()))
		return
	}
	vm := vbase.AutolinksVM{ProjectSettingsVM: base, Max: md.MaxAutolinks,
		CanOrg: s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(ref.Project.OrgID))}
	own := map[string]bool{}
	for _, l := range items {
		own[l.Prefix] = true
		vm.Items = append(vm.Items, vbase.AutolinkRow{ID: l.ID.String(), Prefix: l.Prefix, URL: l.UrlTemplate})
	}
	for _, l := range inherited {
		vm.Inherited = append(vm.Inherited, vbase.AutolinkRow{ID: l.ID.String(), Prefix: l.Prefix, URL: l.UrlTemplate, Hidden: own[l.Prefix]})
	}
	s.render(w, r, http.StatusOK, vbase.AutolinksSettingsPage(vm))
}

func (s *Server) autolinkAdd(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.AddProjectAutolink(r.Context(), c, ref.Project, formVal(r, "prefijo"), formVal(r, "direccion"))
	s.finish(w, r, ref.Base()+"/ajustes/referencias", err, textos.IssuesIRefAnadida.T(r.Context()))
}

func (s *Server) autolinkRemove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/referencias", s.accounts.RemoveProjectAutolink(r.Context(), c, ref.Project, id), textos.IssuesIRefQuitada.T(r.Context()))
}

func (s *Server) autolinkEdit(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	_, err = s.accounts.UpdateProjectAutolink(r.Context(), c, ref.Project, id, formVal(r, "prefijo"), formVal(r, "direccion"))
	s.finish(w, r, ref.Base()+"/ajustes/referencias", err, textos.IssuesIRefGuardada.T(r.Context()))
}

func (s *Server) orgAutolinks(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c) // solo quien administra la organización
	if !ok {
		return
	}
	items, err := s.accounts.OrgAutolinks(r.Context(), c, org)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.IssuesIRefNoLeer.T(r.Context()), textos.IssuesIRefNoCambio.T(r.Context()))
		return
	}
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	vm := vbase.OrgAutolinksVM{OrgVM: s.orgBase(w, r, u, c, org, role, "referencias", textos.IssuesIRefPestana.T(r.Context())), Max: md.MaxOrgAutolinks}
	for _, l := range items {
		vm.Items = append(vm.Items, vbase.AutolinkRow{ID: l.ID.String(), Prefix: l.Prefix, URL: l.UrlTemplate})
	}
	s.render(w, r, http.StatusOK, vbase.OrgAutolinksPage(vm))
}

// orgAutolinkPost es lo común de los tres cambios: la organización de quien la administra y el formulario.
func (s *Server) orgAutolinkPost(w http.ResponseWriter, r *http.Request, c accounts.Caller, done string, change func(store.Organization) error) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/referencias", change(org), done)
}

func (s *Server) orgAutolinkAdd(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	s.orgAutolinkPost(w, r, c, textos.IssuesIRefAnadida.T(r.Context()), func(org store.Organization) error {
		return s.accounts.AddOrgAutolink(r.Context(), c, org, formVal(r, "prefijo"), formVal(r, "direccion"))
	})
}

func (s *Server) orgAutolinkEdit(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.orgAutolinkPost(w, r, c, textos.IssuesIRefGuardada.T(r.Context()), func(org store.Organization) error {
		return s.accounts.UpdateOrgAutolink(r.Context(), c, org, id, formVal(r, "prefijo"), formVal(r, "direccion"))
	})
}

func (s *Server) orgAutolinkRemove(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.orgAutolinkPost(w, r, c, textos.IssuesIRefQuitada.T(r.Context()), func(org store.Organization) error {
		return s.accounts.RemoveOrgAutolink(r.Context(), c, org, id)
	})
}
