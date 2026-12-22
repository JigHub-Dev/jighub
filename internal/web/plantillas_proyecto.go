package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// Crear un proyecto desde una plantilla y marcar un proyecto como plantilla (docs/diseno/plantillas-de-proyecto.md). El trabajo
// está en internal/onboarding.

// TemplateChoice es una plantilla que se puede elegir. Value es «organización/proyecto».
type TemplateChoice struct {
	Value, Description, Visibility string
	Checked                        bool
}

// FromTemplateVM es el formulario «Nuevo proyecto desde una plantilla».
type FromTemplateVM struct {
	Page
	Orgs      []OrgChoice
	Templates []TemplateChoice
	Val       map[string]string
	Vis       []VisOpt
	Error     string
}

func init() {
	auditLabels[onboarding.ActTemplateMarked] = "Marcó un proyecto como plantilla"
	auditLabels[onboarding.ActTemplateUnmarked] = "Dejó de usar un proyecto como plantilla"
	auditLabels[onboarding.ActTemplateUndone] = "Deshizo un alta desde plantilla que no terminó"
}

var visibilityWord = map[string]string{authz.VisPrivate: "privada", authz.VisInternal: "interna", authz.VisPublic: "pública"}

// templateChoices son las plantillas que la persona puede usar, de las organizaciones donde crea o públicas.
func (s *Server) templateChoices(ctx context.Context, u store.User, actor authz.Actor, picked string) ([]TemplateChoice, error) {
	orgs := []uuid.UUID{}
	for _, o := range s.derivableOrgs(ctx, u) {
		orgs = append(orgs, o.ID)
	}
	list, err := s.onb.ListProjectTemplates(ctx, actor, orgs)
	if err != nil {
		return nil, err
	}
	var out []TemplateChoice
	for _, t := range list {
		value := t.OrgSlug + "/" + t.Project.Slug
		out = append(out, TemplateChoice{Value: value, Description: t.Project.Description, Visibility: visibilityWord[t.Project.Visibility], Checked: value == picked})
	}
	return out, nil
}

func (s *Server) renderFromTemplate(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller, val map[string]string, msg string, status int) {
	ctx := r.Context()
	vm := FromTemplateVM{Orgs: s.orgChoices(ctx, u, val["org"]), Val: val, Error: msg}
	vm.Vis = visOptions(val["visibilidad"])
	var err error
	if vm.Templates, err = s.templateChoices(ctx, u, c.Actor, val["desde"]); err != nil {
		vm.Error, status = s.userMessage(err)
	}
	vm.Page = s.pageFor(w, r, u, "Nuevo proyecto desde una plantilla", "proyectos",
		Crumb{Label: "Proyectos", Href: "/proyectos"}, Crumb{Label: "Nuevo", Href: "/nuevo"}, Crumb{Label: "Desde una plantilla"})
	s.render(w, r, status, fromTemplatePage(vm))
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
	if val["visibilidad"] == authz.VisPublic && !s.requireConfirmed(w, r, u) {
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, val["org"])
	if err != nil {
		s.renderFromTemplate(w, r, u, c, val, "Elige la organización donde se crea el proyecto.", http.StatusUnprocessableEntity)
		return
	}
	from, slug, ok := strings.Cut(val["desde"], "/")
	if !ok {
		s.renderFromTemplate(w, r, u, c, val, "Elige la plantilla.", http.StatusUnprocessableEntity)
		return
	}
	res, err := s.onb.CreateFromTemplate(ctx, c, onboarding.NewFromTemplate{Org: org, TemplateOrg: from, TemplateSlug: slug,
		Name: val["nombre"], Title: val["titulo"], Description: val["descripcion"], Visibility: val["visibilidad"]})
	if err != nil {
		msg, status := s.userMessage(err)
		s.renderFromTemplate(w, r, u, c, val, msg, limitStatus(w, r, err, status))
		return
	}
	warnings := res.NotCopied // primero: un aviso largo se recorta por el final
	if len(res.Skipped) > 0 {
		warnings = append(warnings, "No se copiaron, porque suelen llevar secretos: "+strings.Join(res.Skipped, ", ")+".")
	}
	if len(warnings) > 0 {
		s.avisoSet(w, "info", strings.Join(warnings, " "))
	}
	http.Redirect(w, r, "/"+org.Slug+"/"+res.Project.Slug+"/primeros-pasos?nuevo=1", http.StatusSeeOther)
}

// templateMarkPost marca o desmarca el proyecto como plantilla (ajustes → avanzado).
func (s *Server) templateMarkPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok || !s.onbReady(w, r) || !s.formOrFail(w, r) {
		return
	}
	on := formVal(r, "accion") != "desmarcar"
	msg := "Ahora es una plantilla: se pueden crear proyectos a partir de él."
	if !on {
		msg = "Ya no es una plantilla. Los proyectos creados a partir de él no cambian."
	}
	s.finish(w, r, ref.Base()+"/ajustes/avanzado", s.onb.SetProjectTemplate(r.Context(), c, ref.Project, on), msg)
}
