package web

// Encender y apagar secciones de un proyecto (docs/diseno/secciones-del-proyecto.md): la pantalla de Ajustes y lo que el
// resto de la web pregunta antes de enseñar algo de una sección. La puerta de las rutas está en Server.project.

import (
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func (s *Server) registerSecciones(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/ajustes/secciones", s.project(s.sectionsForm))
	p.HandleFunc("POST /{org}/{proj}/ajustes/secciones", s.project(s.sectionsSave))
	p.HandleFunc("POST /{org}/{proj}/ajustes/estimaciones", s.project(s.estimatesSave))
}

// SectionsVM es el dato de Ajustes → Secciones.
type SectionsVM struct {
	ProjectSettingsVM
	CanChange bool // una persona que administra el proyecto, y sin archivar
	// EstimateScale es la escala de estimación de sus issues (internal/issues/estimaciones.go); vacía si no estima.
	EstimateScale string
}

func (s *Server) sectionsForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "secciones", "Secciones")
	if !ok {
		return
	}
	vm := SectionsVM{ProjectSettingsVM: base, CanChange: c.Actor.IsHuman() && !ref.Project.ArchivedAt.Valid}
	if s.issues != nil && !ref.Project.IssuesOff {
		var err error
		if vm.EstimateScale, err = s.issues.EstimateScale(r.Context(), ref.Project.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los ajustes", "Es un fallo nuestro; inténtalo de nuevo.")
			return
		}
	}
	s.render(w, r, http.StatusOK, sectionsPage(vm))
}

// estimatesSave enciende, cambia o apaga las estimaciones de los issues. No borra ninguna.
func (s *Server) estimatesSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if !s.authz.Can(r.Context(), c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		s.fail(w, r, http.StatusForbidden, "Los ajustes son de mantenedores", "Pídele el rol de mantenedor a quien es dueño del proyecto.")
		return
	}
	to := ref.Base() + "/ajustes/secciones"
	if ref.Project.ArchivedAt.Valid || ref.Project.IssuesOff || s.issues == nil {
		s.fail(w, r, http.StatusConflict, "No se puede cambiar", "El proyecto está archivado o tiene los issues apagados.")
		return
	}
	scale := r.PostFormValue("escala")
	err := s.issues.SetEstimateScale(r.Context(), convProject(ref), scale)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "project.updated", ResourceKind: "project", ResourceID: ref.Project.Slug,
			IP: c.IP, Detail: map[string]any{"estimaciones": scale}}.By(c.Actor))
	}
	s.finish(w, r, to, err, "Estimaciones guardadas.")
}

func (s *Server) sectionsSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	out, err := s.accounts.SetProjectSections(r.Context(), c, ref.Project,
		r.PostFormValue("issues") == "on", r.PostFormValue("wiki") == "on", r.PostFormValue("discusiones") == "on")
	if err == nil {
		_, err = s.accounts.SetProjectReadOnly(r.Context(), c, out,
			r.PostFormValue("wiki_lectura") == "on", r.PostFormValue("discusiones_lectura") == "on")
	}
	// El permiso lo decide la operación: a quien no puede cambiar no se le manda a una pantalla que tampoco puede ver.
	to := ref.Base() + "/ajustes/secciones"
	if !s.authz.Can(r.Context(), c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		to = ref.Base()
	}
	s.finish(w, r, to, err, "Secciones guardadas.")
}

// sectionOff contesta a una ruta de una sección apagada. Solo llega quien ya puede ver el proyecto.
func (s *Server) sectionOff(w http.ResponseWriter, r *http.Request, sec secciones.Section) {
	s.fail(w, r, http.StatusNotFound, "Esta sección está apagada", "Este proyecto tiene apagada la sección "+sec.Name()+
		". No se ha borrado nada: quien administra el proyecto la enciende en Ajustes → Secciones.")
}

// subjectOff dice si un asunto de la conversación (un comentario de un issue, de la wiki…) es de una sección apagada. Las
// rutas de comentarios no llevan la sección en la dirección.
func subjectOff(ref ProjectRef, kind string) bool {
	_, off := secciones.FirstOff(ref.Project, secciones.ForSubject(kind))
	return off
}

// issuesOn dice si la página puede enlazar a los issues del proyecto en que está.
func issuesOn(p Page) bool { return p.Proj == nil || !p.Proj.Project.IssuesOff }

func discussionsOn(p Page) bool { return p.Proj != nil && p.Proj.Project.DiscussionsOn }

// discussionsLocked dice si las discusiones se ven y no admiten escritura: la página no ofrece escribir.
func discussionsLocked(p store.Project) bool { return secciones.ReadOnly(p, secciones.Discussions) }

// readOnlyNotice es el aviso fijo de una pantalla de una sección en solo lectura; vacío si no lo está.
func readOnlyNotice(p store.Project, active string) string {
	sec := secciones.Section(active)
	if !secciones.ReadOnly(p, sec) {
		return ""
	}
	return sec.ReadOnlyText()
}

// settingsTabsFor quita de las pestañas de ajustes las de secciones apagadas.
func settingsTabsFor(p store.Project, items []ui.TabItem) []ui.TabItem {
	out := make([]ui.TabItem, 0, len(items))
	for _, it := range items {
		if (it.Key == "discusiones" && !p.DiscussionsOn) || (it.Key == "preguntas" && p.IssuesOff) {
			continue
		}
		out = append(out, it)
	}
	return out
}
