package web

// Encender y apagar secciones de un proyecto (docs/diseno/secciones-del-proyecto.md): la pantalla de Ajustes y lo que el
// resto de la web pregunta antes de enseñar algo de una sección. La puerta de las rutas está en Server.project.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

func (s *Server) registerSecciones(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/ajustes/secciones", s.project(s.sectionsForm))
	p.HandleFunc("POST /{org}/{proj}/ajustes/secciones", s.project(s.sectionsSave))
}

// SectionsVM es el dato de Ajustes → Secciones.
type SectionsVM struct {
	ProjectSettingsVM
	CanChange bool // una persona que administra el proyecto, y sin archivar
}

func (s *Server) sectionsForm(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "secciones", "Secciones")
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, sectionsPage(SectionsVM{ProjectSettingsVM: base, CanChange: c.Actor.IsHuman() && !ref.Project.ArchivedAt.Valid}))
}

func (s *Server) sectionsSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.SetProjectSections(r.Context(), c, ref.Project,
		r.PostFormValue("issues") == "on", r.PostFormValue("wiki") == "on", r.PostFormValue("discusiones") == "on")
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

// settingsTabsFor quita de las pestañas de ajustes las de secciones apagadas.
func settingsTabsFor(p store.Project, items []ui.TabItem) []ui.TabItem {
	if p.DiscussionsOn {
		return items
	}
	out := make([]ui.TabItem, 0, len(items))
	for _, it := range items {
		if it.Key != "discusiones" {
			out = append(out, it)
		}
	}
	return out
}
