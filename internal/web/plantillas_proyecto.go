package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Crear un proyecto desde una plantilla y marcar un proyecto como plantilla (docs/diseno/plantillas-de-proyecto.md). El trabajo
// está en internal/onboarding.

func init() {
	vbase.AuditText(onboarding.ActTemplateMarked, textos.CuentasDatosAuditPlantillaMarca)
	vbase.AuditText(onboarding.ActTemplateUnmarked, textos.CuentasDatosAuditPlantillaQuita)
	vbase.AuditText(onboarding.ActTemplateUndone, textos.CuentasDatosAuditPlantillaDeshecha)
}

var visibilityWord = map[string]idioma.Texto{authz.VisPrivate: textos.CuentasDatosVisPrivada, authz.VisInternal: textos.CuentasDatosVisInterna, authz.VisPublic: textos.CuentasDatosVisPublica}

// templateChoices son las plantillas que la persona puede usar, de las organizaciones donde crea o públicas.
func (s *Server) templateChoices(ctx context.Context, u store.User, actor authz.Actor, picked string) ([]vbase.TemplateChoice, error) {
	orgs := []uuid.UUID{}
	for _, o := range s.derivableOrgs(ctx, u) {
		orgs = append(orgs, o.ID)
	}
	list, err := s.onb.ListProjectTemplates(ctx, actor, orgs)
	if err != nil {
		return nil, err
	}
	var out []vbase.TemplateChoice
	for _, t := range list {
		value := t.OrgSlug + "/" + t.Project.Slug
		out = append(out, vbase.TemplateChoice{Value: value, Description: t.Project.Description, Visibility: visibilityWord[t.Project.Visibility].T(ctx), Checked: value == picked})
	}
	return out, nil
}

func (s *Server) renderFromTemplate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, val map[string]string, msg string, status int) {
	ctx := r.Context()
	vm := vbase.FromTemplateVM{Orgs: s.orgChoices(ctx, u, val["org"]), Val: val, Error: msg, CanCreateOrg: s.canCreateOrg(u)}
	vm.Vis = visOptionsIn(r.Context(), val["visibilidad"])
	if msg == "" {
		vm.Notice = otherOwner(ctx, vm.Orgs, val["org"])
	}
	var err error
	if vm.Templates, err = s.templateChoices(ctx, u, c.Actor, val["desde"]); err != nil {
		vm.Error, status = s.userMessageIn(r.Context(), err)
	}
	vm.Page = s.pageFor(w, r, u, textos.CuentasDatosNuevoDesdePlantilla.T(ctx), "proyectos",
		vbase.Crumb{Label: textos.ComunProyectos.T(ctx), Href: "/proyectos"}, vbase.Crumb{Label: textos.CuentasDatosNuevo.T(ctx), Href: "/nuevo"}, vbase.Crumb{Label: textos.CuentasDatosDesdePlantilla.T(ctx)})
	if status >= http.StatusBadRequest && status != http.StatusUnprocessableEntity {
		setNotice(w, r, vm.Error)
	}
	s.render(w, r, status, vbase.FromTemplatePage(vm))
}

func (s *Server) fromTemplateForm(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.onbReady(w, r) || s.sentToCreateOrg(w, r, u) {
		return
	}
	q := r.URL.Query()
	proposed := s.underTemplate(r.Context(), u, c.Actor, q.Get("desde"), s.proposedFor(r.Context(), s.orgChoices(r.Context(), u, q.Get("org"))))
	if q.Get("desde") == "" { // sin plantilla elegida no se sabe hasta dónde llega: se marca privado
		proposed = authz.VisPrivate
	}
	s.renderFromTemplate(w, r, u, c, map[string]string{"org": q.Get("org"), "desde": q.Get("desde"), "visibilidad": proposed}, "", http.StatusOK)
}

func (s *Server) fromTemplatePost(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	ctx := r.Context()
	val := map[string]string{"org": formVal(r, "org"), "desde": formVal(r, "desde"), "nombre": formVal(r, "nombre"),
		"titulo": formVal(r, "titulo"), "descripcion": formVal(r, "descripcion"), "visibilidad": formVal(r, "visibilidad")}
	// Sin decir nada vale la de la organización bajo la de la plantilla, resuelta aquí: si es pública también pide confirmar.
	if val["visibilidad"] == "" {
		val["visibilidad"] = s.underTemplate(ctx, u, c.Actor, val["desde"], s.proposedFor(ctx, s.orgChoices(ctx, u, val["org"])))
	}
	org, err := s.q.GetOrgBySlug(ctx, val["org"])
	if err != nil || !s.mayName(ctx, c, org, u) {
		s.renderFromTemplate(w, r, u, c, val, textos.CuentasDatosEligeOrg.T(ctx), http.StatusUnprocessableEntity)
		return
	}
	from, slug, ok := strings.Cut(val["desde"], "/")
	if !ok {
		s.renderFromTemplate(w, r, u, c, val, textos.CuentasDatosEligePlantilla.T(ctx), http.StatusUnprocessableEntity)
		return
	}
	res, err := s.onb.CreateFromTemplate(ctx, c, onboarding.NewFromTemplate{Org: org, TemplateOrg: from, TemplateSlug: slug,
		Name: val["nombre"], Title: val["titulo"], Description: val["descripcion"], Visibility: val["visibilidad"]})
	if err != nil {
		msg, status := s.userMessageIn(r.Context(), err)
		s.renderFromTemplate(w, r, u, c, val, msg, limitStatus(w, r, err, status))
		return
	}
	warnings := res.NotCopied // primero: un aviso largo se recorta por el final
	if len(res.Skipped) > 0 {
		warnings = append(warnings, textos.CuentasDatosNoSeCopiaronSecretos.T(ctx, strings.Join(res.Skipped, ", ")))
	}
	if len(warnings) > 0 {
		s.avisoSet(w, "info", strings.Join(warnings, " "))
	}
	http.Redirect(w, r, "/"+org.Slug+"/"+res.Project.Slug+"/primeros-pasos?nuevo=1", http.StatusSeeOther)
}

// templateMarkPost marca o desmarca el proyecto como plantilla (ajustes → avanzado).
func (s *Server) templateMarkPost(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "accion") != "desmarcar"
	msg := textos.CuentasDatosAhoraEsPlantilla.T(r.Context())
	if !on {
		msg = textos.CuentasDatosYaNoEsPlantilla.T(r.Context())
	}
	s.finish(w, r, ref.Base()+"/ajustes/avanzado", s.onb.SetProjectTemplate(r.Context(), c, ref.Project, on), msg)
}
