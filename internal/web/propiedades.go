package web

// Propiedades de los proyectos de una organización (docs/diseno/propiedades-de-proyecto.md): la pestaña «Propiedades» de la
// organización (dueños), la de los ajustes de un proyecto y el filtro de la lista de proyectos. Las reglas están en
// internal/accounts/propiedades.go.

import (
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		const b = "/orgs/{org}/propiedades"
		g.HandleFunc("GET "+b, s.acct(s.orgProperties))
		g.HandleFunc("POST "+b, s.acct(s.orgPropertyCreate))
		g.HandleFunc("POST "+b+"/{id}/editar", s.acct(s.orgPropertyEdit))
		g.HandleFunc("POST "+b+"/{id}/borrar", s.acct(s.orgPropertyDelete))
		p.HandleFunc("GET /{org}/{proj}/ajustes/propiedades", s.project(s.projProperties))
		p.HandleFunc("POST /{org}/{proj}/ajustes/propiedades", s.project(s.projPropertiesSave))
	})
	auditLabels[audit.OrgPropertyCreated] = "Creó una propiedad de proyectos"
	auditLabels[audit.OrgPropertyChanged] = "Cambió una propiedad de proyectos"
	auditLabels[audit.OrgPropertyDeleted] = "Borró una propiedad de proyectos"
	auditLabels[audit.ProjectPropertiesChanged] = "Cambió las propiedades de un proyecto"
}

// propertyParam es el nombre del campo de una propiedad en los formularios y en la dirección del filtro.
const propertyParam = "prop-"

// unsetProperty es lo que manda el filtro para «Sin valor». Es un carácter invisible: ningún valor puede llevarlo
// (accounts.propertyText los rechaza), así que no se confunde con uno.
const unsetProperty = "\u2063"

// PropertyField es una propiedad en un formulario.
type PropertyField struct {
	ID    string
	Name  string
	List  bool
	Value string
	// Options son los valores que se pueden elegir; OptionsText, los de la definición, uno por línea.
	Options     []string
	OptionsText string
	Required    bool
	Default     string
}

// OrgPropertiesVM es la pestaña Propiedades de la organización.
type OrgPropertiesVM struct {
	OrgVM
	Props []PropertyField
}

// ProjectPropertiesVM es la pestaña Propiedades de los ajustes de un proyecto.
type ProjectPropertiesVM struct {
	ProjectSettingsVM
	Props     []PropertyField
	CanChange bool // sin archivar
}

// PropertyFilterVM es el filtro de la lista de proyectos.
type PropertyFilterVM struct {
	Fields []PropertyField
	Active bool // hay algún filtro puesto
}

// requiredHint es la ayuda bajo el campo de una propiedad obligatoria en los ajustes de un proyecto.
func requiredHint(required bool) string {
	if required {
		return "Obligatoria."
	}
	return ""
}

func propertyField(d store.OrgProperty) PropertyField {
	return PropertyField{ID: d.ID.String(), Name: d.Name, List: d.Kind == accounts.PropertyList,
		Options: d.Options, OptionsText: strings.Join(d.Options, "\n"), Required: d.Required, Default: d.DefaultValue}
}

// withPropertiesTab pone la pestaña de ajustes solo a quien es de la organización: a los demás la página no les existe.
func withPropertiesTab(vm ProjectSettingsVM, tabs []ui.TabItem) []ui.TabItem {
	if vm.OrgRole == authz.RoleNone {
		return tabs
	}
	at := len(tabs)
	for i, t := range tabs {
		if t.Key == "acceso" {
			at = i + 1
		}
	}
	return slices.Insert(tabs, at, ui.TabItem{Key: "propiedades", Label: "Propiedades", Href: vm.Ref.Base() + "/ajustes/propiedades"})
}

func (s *Server) loadOrgProperties(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, authz.Role, bool) {
	org, role, ok := s.loadOrg(w, r, c)
	if ok && !s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, role, false
	}
	return org, role, ok
}

func (s *Server) orgProperties(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrgProperties(w, r, c)
	if !ok {
		return
	}
	defs, err := s.q.ListOrgProperties(r.Context(), org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las propiedades", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm := OrgPropertiesVM{OrgVM: s.orgBase(w, r, u, c, org, role, "propiedades", "Propiedades")}
	for _, d := range defs {
		vm.Props = append(vm.Props, propertyField(d))
	}
	s.render(w, r, http.StatusOK, orgPropertiesPage(vm))
}

// propertyInput lee el formulario de definir o cambiar una propiedad, ya analizado. Al cambiarla no viaja la clase.
func propertyInput(r *http.Request) accounts.PropertyInput {
	return accounts.PropertyInput{Name: r.PostFormValue("nombre"), Kind: r.PostFormValue("clase"),
		Options:  strings.Split(r.PostFormValue("valores"), "\n"),
		Required: r.PostFormValue("obligatoria") != "", Default: r.PostFormValue("omision")}
}

func (s *Server) orgPropertyCreate(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrgProperties(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.CreateProperty(r.Context(), c, org, propertyInput(r))
	s.finish(w, r, "/orgs/"+org.Slug+"/propiedades", err, "Propiedad creada.")
}

func (s *Server) orgPropertyEdit(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrgProperties(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	err = s.accounts.UpdateProperty(r.Context(), c, org, id, propertyInput(r))
	s.finish(w, r, "/orgs/"+org.Slug+"/propiedades", err, "Propiedad guardada.")
}

func (s *Server) orgPropertyDelete(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, ok := s.loadOrgProperties(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/propiedades", s.accounts.DeleteProperty(r.Context(), c, org, id), "Propiedad borrada.")
}

func (s *Server) projProperties(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "propiedades", "Propiedades")
	if !ok {
		return
	}
	if base.OrgRole == authz.RoleNone {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	defs, err := s.q.ListOrgProperties(ctx, ref.Project.OrgID)
	var values map[uuid.UUID]map[uuid.UUID]string
	if err == nil {
		values, err = accounts.ProjectPropertyValues(ctx, s.q, ref.Project.OrgID, []uuid.UUID{ref.Project.ID})
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las propiedades", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm := ProjectPropertiesVM{ProjectSettingsVM: base, CanChange: !ref.Project.ArchivedAt.Valid}
	for _, d := range defs {
		f := propertyField(d)
		f.Value = values[ref.Project.ID][d.ID]
		vm.Props = append(vm.Props, f)
	}
	s.render(w, r, http.StatusOK, projPropertiesPage(vm))
}

func (s *Server) projPropertiesSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	values := map[uuid.UUID]string{}
	for k := range r.PostForm {
		raw, found := strings.CutPrefix(k, propertyParam)
		if !found {
			continue
		}
		if id, err := uuid.Parse(raw); err == nil {
			values[id] = r.PostFormValue(k)
		}
	}
	err := s.accounts.SetProjectProperties(r.Context(), c, ref.Project, values)
	// El permiso lo decide la operación: a quien no puede cambiar no se le manda a una pantalla que tampoco puede ver.
	to := ref.Base() + "/ajustes/propiedades"
	if !s.authz.Can(r.Context(), c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		to = ref.Base()
	}
	s.finish(w, r, to, err, "Propiedades guardadas.")
}

// shownProperties es lo que la lista enseña de un proyecto: lo puesto («nombre: valor») y las obligatorias que le faltan.
type shownProperties struct {
	Set     []string
	Missing []string
}

// orgPropertyFilter recorta la lista a lo que piden los filtros de la dirección y dice con qué se puede filtrar y qué tiene
// puesto cada proyecto. Quien llama ya comprobó que quien mira es de la organización (loadOrg), y visible son los proyectos de
// ella que puede leer: de ningún otro se leen valores ni salen sugerencias.
func (s *Server) orgPropertyFilter(r *http.Request, org uuid.UUID, visible []store.Project) ([]store.Project, *PropertyFilterVM, map[uuid.UUID]shownProperties, error) {
	ctx := r.Context()
	defs, err := s.q.ListOrgProperties(ctx, org)
	if err != nil || len(defs) == 0 {
		return visible, nil, nil, err
	}
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		ids[i] = p.ID
	}
	values, err := accounts.ProjectPropertyValues(ctx, s.q, org, ids)
	if err != nil {
		return nil, nil, nil, err
	}
	vm := &PropertyFilterVM{}
	want := map[uuid.UUID]string{}
	for _, d := range defs {
		f := propertyField(d)
		f.Value = r.URL.Query().Get(propertyParam + f.ID)
		switch f.Value {
		case "":
		case unsetProperty:
			want[d.ID], vm.Active = "", true
		default:
			want[d.ID], vm.Active = f.Value, true
		}
		if !f.List { // las sugerencias de texto salen solo de lo que se puede ver
			f.Options = nil
			for _, p := range visible {
				v := values[p.ID][d.ID]
				if v != "" && !slices.ContainsFunc(f.Options, func(o string) bool { return strings.EqualFold(o, v) }) {
					f.Options = append(f.Options, v)
				}
			}
			slices.Sort(f.Options)
		}
		if f.Value != "" && f.Value != unsetProperty { // lo elegido sigue elegido aunque ya no lo tenga nadie
			if i := slices.IndexFunc(f.Options, func(o string) bool { return strings.EqualFold(o, f.Value) }); i >= 0 {
				f.Value = f.Options[i]
			} else {
				f.Options = append(slices.Clone(f.Options), f.Value)
			}
		}
		vm.Fields = append(vm.Fields, f)
	}
	var out []store.Project
	shown := map[uuid.UUID]shownProperties{}
	for _, p := range visible {
		if !accounts.MatchProperties(values[p.ID], want) {
			continue
		}
		out = append(out, p)
		row := shownProperties{Missing: accounts.MissingProperties(defs, values[p.ID])}
		for _, d := range defs {
			if v := values[p.ID][d.ID]; v != "" {
				row.Set = append(row.Set, d.Name+": "+v)
			}
		}
		shown[p.ID] = row
	}
	return out, vm, shown, nil
}
