package web

// Ajustes → Notas de versión: qué etiquetas forman sección en las notas generadas, en qué orden, y cuáles dejan un cambio fuera
// (internal/releases/agrupar.go).

import (
	"net/http"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/notas-de-version"
		p.HandleFunc("GET "+b, s.project(s.noteSettingsPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.noteSettingsSave)))
	})
	vbase.AuditText(audit.ReleaseNotesSettings, textos.RevisionUnionAudNotasVersion)
}

// noteSettingsVM arma la pantalla con lo guardado. ok=false: ya respondió.
func (s *Server) noteSettingsVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vrevision.NoteSettingsVM, bool) {
	base, _, ok := s.settingsBase(w, r, ref, u, "notas", textos.RevisionUnionNVTitulo.T(r.Context()))
	if !ok {
		return vrevision.NoteSettingsVM{}, false
	}
	vm := vrevision.NoteSettingsVM{PS: base}
	rules, custom, err := s.rels.NoteRules(r.Context(), ref.Project.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionUnionNVNoLeer.T(r.Context()), textos.RevisionUnionNVFalloNuestro.T(r.Context()))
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

func (s *Server) noteSettingsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if vm, ok := s.noteSettingsVM(w, r, ref, u); ok {
		s.render(w, r, http.StatusOK, vrevision.NoteSettingsView(vm))
	}
}

func (s *Server) noteSettingsSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	sections, exclude := r.PostFormValue("secciones"), r.PostFormValue("fuera")
	_, err := s.rels.SaveNoteRules(r.Context(), ref.Project, authz.ActorOf(u),
		releases.NoteRules{Sections: releases.ParseNoteSections(sections), Exclude: releases.ParseNoteExclude(exclude)})
	if err == nil {
		s.finish(w, r, ref.Base()+"/ajustes/notas-de-version", nil, textos.RevisionUnionNVGuardado.T(r.Context()))
		return
	}
	vm, ok := s.noteSettingsVM(w, r, ref, &u)
	if !ok {
		return
	}
	vm.Sections, vm.Exclude = sections, exclude
	status := http.StatusUnprocessableEntity
	if releases.IsUserError(err) {
		vm.Alert = idioma.Mensaje(r.Context(), err)
	} else {
		status, vm.Alert = http.StatusInternalServerError, ownFault(r.Context(), textos.RevisionUnionNVNoGuardado.T(r.Context()), err)
	}
	s.render(w, r, status, vrevision.NoteSettingsView(vm))
}
