package web

// Referencias automáticas (docs/diseno/referencias-automaticas.md): la pestaña «Referencias» de los ajustes de un proyecto, la
// de la organización (dueños) y lo que las pinta fuera del markdown de una conversación (motivos y títulos).

import (
	"context"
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
	auditLabels[audit.ProjectAutolinkAdded] = "Añadió una referencia automática"
	auditLabels[audit.ProjectAutolinkRemoved] = "Quitó una referencia automática"
	auditLabels[audit.ProjectAutolinkChanged] = "Cambió una referencia automática"
	auditLabels[audit.OrgAutolinkAdded] = "Añadió una referencia automática de la organización"
	auditLabels[audit.OrgAutolinkChanged] = "Cambió una referencia automática de la organización"
	auditLabels[audit.OrgAutolinkRemoved] = "Quitó una referencia automática de la organización"
}

// AutolinkRow es una regla en una pantalla.
type AutolinkRow struct {
	ID, Prefix, URL string
	// Hidden: es de la organización y el proyecto tiene una con el mismo prefijo, que es la que rige.
	Hidden bool
}

// AutolinksVM es la pestaña Referencias de los ajustes de un proyecto.
type AutolinksVM struct {
	ProjectSettingsVM
	Items []AutolinkRow
	Max   int
	// Inherited son las de la organización; solo se llenan para quien es de ella.
	Inherited []AutolinkRow
	CanOrg    bool // puede cambiar las de la organización
}

// OrgAutolinksVM es la pestaña Referencias de la organización.
type OrgAutolinksVM struct {
	OrgVM
	Items []AutolinkRow
	Max   int
}

// autolinked es un motivo o un título con sus referencias automáticas. No va dentro de un enlace.
func autolinked(text string, rules []md.Autolink) templ.Component {
	return templ.Raw(md.AutolinkText(text, rules))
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

func (l *listRefs) beside(p store.Project, text string) templ.Component {
	if !strings.ContainsAny(text, "0123456789") {
		return nil
	}
	rules, known := l.rules[p.ID]
	if !known {
		rules = l.s.conv.Autolinks(rls.WithOrg(l.ctx, p.OrgID), p.ID)
		l.rules[p.ID] = rules
	}
	return refsBeside(text, rules)
}

func (s *Server) autolinksPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "referencias", "Referencias")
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las referencias", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm := AutolinksVM{ProjectSettingsVM: base, Max: md.MaxAutolinks,
		CanOrg: s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(ref.Project.OrgID))}
	own := map[string]bool{}
	for _, l := range items {
		own[l.Prefix] = true
		vm.Items = append(vm.Items, AutolinkRow{ID: l.ID.String(), Prefix: l.Prefix, URL: l.UrlTemplate})
	}
	for _, l := range inherited {
		vm.Inherited = append(vm.Inherited, AutolinkRow{ID: l.ID.String(), Prefix: l.Prefix, URL: l.UrlTemplate, Hidden: own[l.Prefix]})
	}
	s.render(w, r, http.StatusOK, autolinksSettingsPage(vm))
}

func (s *Server) autolinkAdd(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.AddProjectAutolink(r.Context(), c, ref.Project, formVal(r, "prefijo"), formVal(r, "direccion"))
	s.finish(w, r, ref.Base()+"/ajustes/referencias", err, "Referencia añadida.")
}

func (s *Server) autolinkRemove(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, ref.Base()+"/ajustes/referencias", s.accounts.RemoveProjectAutolink(r.Context(), c, ref.Project, id), "Referencia quitada.")
}

func (s *Server) autolinkEdit(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	s.finish(w, r, ref.Base()+"/ajustes/referencias", err, "Referencia guardada.")
}

func (s *Server) orgAutolinks(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c) // solo quien administra la organización
	if !ok {
		return
	}
	items, err := s.accounts.OrgAutolinks(r.Context(), c, org)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las referencias", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	vm := OrgAutolinksVM{OrgVM: s.orgBase(w, r, u, c, org, role, "referencias", "Referencias"), Max: md.MaxOrgAutolinks}
	for _, l := range items {
		vm.Items = append(vm.Items, AutolinkRow{ID: l.ID.String(), Prefix: l.Prefix, URL: l.UrlTemplate})
	}
	s.render(w, r, http.StatusOK, orgAutolinksPage(vm))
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
	s.orgAutolinkPost(w, r, c, "Referencia añadida.", func(org store.Organization) error {
		return s.accounts.AddOrgAutolink(r.Context(), c, org, formVal(r, "prefijo"), formVal(r, "direccion"))
	})
}

func (s *Server) orgAutolinkEdit(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.orgAutolinkPost(w, r, c, "Referencia guardada.", func(org store.Organization) error {
		return s.accounts.UpdateOrgAutolink(r.Context(), c, org, id, formVal(r, "prefijo"), formVal(r, "direccion"))
	})
}

func (s *Server) orgAutolinkRemove(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.orgAutolinkPost(w, r, c, "Referencia quitada.", func(org store.Organization) error {
		return s.accounts.RemoveOrgAutolink(r.Context(), c, org, id)
	})
}
