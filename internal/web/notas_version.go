package web

// Ajustes → Notas de versión: qué etiquetas forman sección en las notas generadas, en qué orden, y cuáles dejan un cambio fuera
// (internal/releases/agrupar.go).

import (
	"net/http"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/releases"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/notas-de-version"
		p.HandleFunc("GET "+b, s.project(s.noteSettingsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.noteSettingsSave)))
	})
	auditLabels[audit.ReleaseNotesSettings] = "Cambió cómo se escriben las notas de versión"
}

// NoteSettingsVM es la pantalla.
type NoteSettingsVM struct {
	PS                ProjectSettingsVM
	Sections, Exclude string   // lo escrito en los dos campos
	Custom            bool     // las secciones son de este proyecto, no las de omisión
	Labels            []string // las etiquetas del proyecto, para escribirlas bien
	Alert             string
}

// noteSettingsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) noteSettingsVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (NoteSettingsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "notas", "Notas de versión")
	if !ok {
		return NoteSettingsVM{}, false
	}
	vm := NoteSettingsVM{PS: base}
	rules, custom, err := s.rels.NoteRules(r.Context(), ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No se pudieron leer los ajustes", "Es un fallo nuestro; inténtalo de nuevo.")
		return vm, false
	}
	vm.Custom = custom
	if custom {
		vm.Sections = releases.FormatNoteSections(rules.Sections)
	}
	vm.Exclude = strings.Join(rules.Exclude, ", ")
	if list, err := s.labels.Effective(r.Context(), convProject(ref)); err != nil {
		s.logErr(r, err)
	} else {
		for _, l := range list {
			vm.Labels = append(vm.Labels, l.Name)
		}
	}
	return vm, true
}

func (s *Server) noteSettingsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if vm, ok := s.noteSettingsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, noteSettingsView(vm))
	}
}

func (s *Server) noteSettingsSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	sections, exclude := r.PostFormValue("secciones"), r.PostFormValue("fuera")
	_, err := s.rels.SaveNoteRules(r.Context(), ref.Project, authz.ActorOf(u),
		releases.NoteRules{Sections: releases.ParseNoteSections(sections), Exclude: releases.ParseNoteExclude(exclude)})
	if err == nil {
		s.finish(w, r, ref.Base()+"/ajustes/notas-de-version", nil, "Guardado. Vale para las notas que se generen desde ahora.")
		return
	}
	vm, ok := s.noteSettingsVM(w, r, ref, &u)
	if !ok {
		return
	}
	vm.Sections, vm.Exclude = sections, exclude
	status := http.StatusUnprocessableEntity
	if releases.IsUserError(err) {
		vm.Alert = err.Error()
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), "No se guardó. Prueba otra vez en un momento.", err)
	}
	s.render(w, r, status, noteSettingsView(vm))
}
