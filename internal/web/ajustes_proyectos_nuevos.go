package web

// Ajustes de la organización para sus proyectos nuevos (docs/diseno/ajustes-de-proyectos-nuevos.md): la pantalla
// /orgs/{org}/proyectos-nuevos y la visibilidad que proponen los formularios de alta. Las reglas están en
// internal/accounts/proyectos_nuevos.go.

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/rls"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/proyectos-nuevos", s.acct(s.orgNewProjects))
		g.HandleFunc("POST /orgs/{org}/proyectos-nuevos", s.acct(s.orgNewProjectsSave))
	})
	vbase.AuditLabels[audit.OrgNewProjectsChanged] = textos.ProyectoAjustesAuditNuevosAjustes.En(idioma.ES)
}

func (s *Server) renderOrgNewProjects(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, org store.Organization, vm vbase.OrgNewProjectsVM, status int) {
	role, _ := s.authz.OrgRole(r.Context(), c.Actor, org.ID)
	vm.OrgVM = s.orgBase(w, r, u, c, org, role, "proyectos-nuevos", textos.ProyectoAjustesNvoTitulo.T(r.Context()))
	s.render(w, r, status, vbase.OrgNewProjectsPage(vm))
}

func (s *Server) orgNewProjects(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c) // solo quien administra la organización
	if !ok {
		return
	}
	d, err := accounts.NewProjectDefaultsOfOrg(r.Context(), s.q, org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesNvoNoLeidos.T(r.Context()), textos.ProyectoAjustesRegRecarga.T(r.Context()))
		return
	}
	vm := vbase.OrgNewProjectsVM{Visibility: d.Visibility, Labels: labels.FormatSet(d.Labels), Off: d.SectionsOff}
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
	vm := vbase.OrgNewProjectsVM{Visibility: formVal(r, "visibilidad"), Labels: r.PostFormValue("etiquetas")}
	for _, x := range r.PostForm["apagada"] { // las que no existen las rechaza SetNewProjectDefaults
		vm.Off = append(vm.Off, secciones.Section(x))
	}
	set, err := labels.ParseSet(vm.Labels)
	if err != nil { // lo escrito se queda en el formulario
		vm.Error = textos.ProyectoAjustesNvoNoEtiquetas.T(r.Context(), textos.IssuesEMensaje(r.Context(), err))
		s.renderOrgNewProjects(w, r, u, c, org, vm, http.StatusUnprocessableEntity)
		return
	}
	err = s.accounts.SetNewProjectDefaults(r.Context(), c, org, accounts.NewProjectDefaults{Visibility: vm.Visibility, Labels: set, SectionsOff: vm.Off})
	if err != nil && accounts.KindOf(err) == accounts.KindInvalid {
		vm.Error = textos.ProyectoAjustesNvoNoGuardado.T(r.Context(), idioma.Mensaje(r.Context(), err))
		s.renderOrgNewProjects(w, r, u, c, org, vm, http.StatusUnprocessableEntity)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/proyectos-nuevos", err, textos.ProyectoAjustesNvoGuardado.T(r.Context()))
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
func (s *Server) proposedFor(ctx context.Context, orgs []vbase.OrgChoice) string {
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
	s.render(w, r, http.StatusOK, vbase.VisFieldset(s.newProjectVis(ctx, u, orgs, vis)))
}
