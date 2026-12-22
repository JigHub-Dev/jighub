package web

// Ajustes de la organización para sus proyectos nuevos (docs/diseno/ajustes-de-proyectos-nuevos.md): la pantalla
// /orgs/{org}/proyectos-nuevos y la visibilidad que proponen los formularios de alta. Las reglas están en
// internal/accounts/proyectos_nuevos.go.

import (
	"context"
	"log/slog"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/labels"
	"jighub/internal/rls"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/proyectos-nuevos", s.acct(s.orgNewProjects))
		g.HandleFunc("POST /orgs/{org}/proyectos-nuevos", s.acct(s.fresh(s.orgNewProjectsSave)))
	})
	auditLabels[audit.OrgNewProjectsChanged] = "Cambió los ajustes de los proyectos nuevos"
}

// OrgNewProjectsVM es la pestaña «Proyectos nuevos» de la organización. Labels es lo escrito, una etiqueta por línea.
type OrgNewProjectsVM struct {
	OrgVM
	Visibility string
	Labels     string
	Off        []secciones.Section // las que nacen apagadas
	Error      string
}

func (vm OrgNewProjectsVM) off(s secciones.Section) bool { return slices.Contains(vm.Off, s) }

func (s *Server) renderOrgNewProjects(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, vm OrgNewProjectsVM, status int) {
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	vm.OrgVM = s.orgBase(w, r, u, c, org, role, "proyectos-nuevos", "Proyectos nuevos")
	s.render(w, r, status, orgNewProjectsPage(vm))
}

func (s *Server) orgNewProjects(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c) // solo quien administra la organización
	if !ok {
		return
	}
	d, err := accounts.NewProjectDefaultsOfOrg(r.Context(), s.q, org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los ajustes", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm := OrgNewProjectsVM{Visibility: d.Visibility, Labels: labels.FormatSet(d.Labels), Off: d.SectionsOff}
	if r.URL.Query().Get("de") == "fabrica" { // solo rellena el formulario: no guarda nada
		vm.Labels = labels.FormatSet(labels.FactorySet())
	}
	s.renderOrgNewProjects(w, r, u, c, org, vm, http.StatusOK)
}

func (s *Server) orgNewProjectsSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	vm := OrgNewProjectsVM{Visibility: formVal(r, "visibilidad"), Labels: r.PostFormValue("etiquetas")}
	for _, x := range r.PostForm["apagada"] { // las que no existen las rechaza SetNewProjectDefaults
		vm.Off = append(vm.Off, secciones.Section(x))
	}
	set, err := labels.ParseSet(vm.Labels)
	if err != nil { // lo escrito se queda en el formulario
		vm.Error = "No se guardó nada. Etiquetas, " + err.Error() + "."
		s.renderOrgNewProjects(w, r, u, c, org, vm, http.StatusUnprocessableEntity)
		return
	}
	err = s.accounts.SetNewProjectDefaults(r.Context(), c, org, accounts.NewProjectDefaults{Visibility: vm.Visibility, Labels: set, SectionsOff: vm.Off})
	if err != nil && accounts.KindOf(err) == accounts.KindInvalid {
		vm.Error = "No se guardó nada. " + err.Error()
		s.renderOrgNewProjects(w, r, u, c, org, vm, http.StatusUnprocessableEntity)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/proyectos-nuevos", err, "Guardado. Vale para los proyectos que se creen desde ahora.")
}

// ---------- lo que proponen los formularios de alta ----------

// proposedVisibility es la que un formulario de alta trae marcada en esa organización: la suya por omisión, o «Privado».
func (s *Server) proposedVisibility(ctx context.Context, org store.Organization) string {
	v, err := accounts.DefaultVisibility(rls.WithOrg(ctx, org.ID), s.q, org)
	if err != nil {
		slog.ErrorContext(ctx, "proyectos nuevos: no se pudo leer la visibilidad por omisión", "organización", org.ID, "error", err)
	}
	if v == "" {
		return authz.VisPrivate
	}
	return v
}

// proposedFor es proposedVisibility de la organización elegida en el formulario (una de las que ofrece orgChoices).
func (s *Server) proposedFor(ctx context.Context, orgs []OrgChoice) string {
	for _, o := range orgs {
		if !o.Selected {
			continue
		}
		if org, err := s.q.GetOrgBySlug(ctx, o.Slug); err == nil {
			return s.proposedVisibility(ctx, org)
		}
	}
	return authz.VisPrivate
}

// underTemplate rebaja la propuesta hasta la visibilidad de la plantilla elegida («organización/proyecto»). Si no se puede
// saber cuál es, privado.
func (s *Server) underTemplate(ctx context.Context, u store.User, actor authz.Actor, from, proposed string) string {
	if from == "" || proposed == authz.VisPrivate || s.onb == nil {
		return proposed
	}
	orgs := []uuid.UUID{}
	for _, o := range s.derivableOrgs(ctx, u) {
		orgs = append(orgs, o.ID)
	}
	list, err := s.onb.ListProjectTemplates(ctx, actor, orgs)
	if err != nil {
		return authz.VisPrivate
	}
	for _, t := range list {
		if t.OrgSlug+"/"+t.Project.Slug != from {
			continue
		}
		switch {
		case t.Project.Visibility == authz.VisPublic:
			return proposed
		case t.Project.Visibility == authz.VisInternal:
			return authz.VisInternal
		}
	}
	return authz.VisPrivate
}

// visibilityField vuelve a pintar «Quién puede leerlo» al cambiar de organización o de plantilla: cada una propone lo suyo.
func (s *Server) visibilityField(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	q := r.URL.Query()
	orgs := s.orgChoices(ctx, u, q.Get("org"))
	vis := s.underTemplate(ctx, u, c.Actor, q.Get("desde"), s.proposedFor(ctx, orgs))
	s.render(w, r, http.StatusOK, visFieldset(s.newProjectVis(ctx, u, orgs, vis)))
}
