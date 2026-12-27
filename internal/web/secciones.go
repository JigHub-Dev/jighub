package web

// Encender y apagar secciones de un proyecto (docs/diseno/secciones-del-proyecto.md): la pantalla de Ajustes y lo que el
// resto de la web pregunta antes de enseñar algo de una sección. La puerta de las rutas está en Server.project.

import (
	"context"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func (s *Server) registerSecciones(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/ajustes/secciones", s.project(s.sectionsForm))
	p.HandleFunc("POST /{org}/{proj}/ajustes/secciones", s.project(s.sectionsSave))
	p.HandleFunc("POST /{org}/{proj}/ajustes/estimaciones", s.project(s.estimatesSave))
}

func (s *Server) sectionsForm(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "secciones", textos.CuentasDatosSecciones.T(r.Context()))
	if !ok {
		return
	}
	vm := vcuentas.SectionsVM{ProjectSettingsVM: base, CanChange: c.Actor.IsHuman() && !ref.Project.ArchivedAt.Valid}
	if s.issues != nil && !ref.Project.IssuesOff {
		var err error
		if vm.EstimateScale, err = s.issues.EstimateScale(r.Context(), ref.Project.ID); err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoLeerLosAjustes.T(r.Context()), textos.CuentasDatosFalloNuestro.T(r.Context()))
			return
		}
	}
	s.render(w, r, http.StatusOK, vcuentas.SectionsPage(vm))
}

// estimatesSave enciende, cambia o apaga las estimaciones de los issues. No borra ninguna.
func (s *Server) estimatesSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	if !s.authz.Can(r.Context(), c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		s.fail(w, r, http.StatusForbidden, textos.CuentasDatosAjustesMantenedores.T(r.Context()), textos.CuentasDatosPideMantenedor.T(r.Context()))
		return
	}
	to := ref.Base() + "/ajustes/secciones"
	if ref.Project.ArchivedAt.Valid || ref.Project.IssuesOff || s.issues == nil {
		s.fail(w, r, http.StatusConflict, textos.CuentasDatosNoSePuedeCambiar.T(r.Context()), textos.CuentasDatosArchivadoOApagados.T(r.Context()))
		return
	}
	scale := r.PostFormValue("escala")
	err := s.issues.SetEstimateScale(r.Context(), convProject(ref), scale)
	if err == nil {
		s.audit.Log(r.Context(), audit.Event{OrgID: &ref.Org.ID, Action: "project.updated", ResourceKind: "project", ResourceID: ref.Project.Slug,
			IP: c.IP, Detail: map[string]any{"estimaciones": scale}}.By(c.Actor))
	}
	s.finish(w, r, to, err, textos.CuentasDatosEstimacionesGuardadas.T(r.Context()))
}

func (s *Server) sectionsSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	_, err := s.accounts.SaveProjectSections(r.Context(), c, ref.Project,
		r.PostFormValue("issues") == "on", r.PostFormValue("wiki") == "on", r.PostFormValue("discusiones") == "on",
		r.PostFormValue("wiki_lectura") == "on", r.PostFormValue("discusiones_lectura") == "on")
	// El permiso lo decide la operación: a quien no puede cambiar no se le manda a una pantalla que tampoco puede ver.
	to := ref.Base() + "/ajustes/secciones"
	if !s.authz.Can(r.Context(), c.Actor, authz.ProjectSettings, authz.ProjectRes(ref.Project)) {
		to = ref.Base()
	}
	s.finish(w, r, to, err, textos.CuentasDatosSeccionesGuardadas.T(r.Context()))
}

// sectionOff contesta a una ruta de una sección apagada. Solo llega quien ya puede ver el proyecto.
func (s *Server) sectionOff(w http.ResponseWriter, r *http.Request, sec secciones.Section) {
	s.fail(w, r, http.StatusNotFound, textos.CuentasDatosSeccionApagada.T(r.Context()), textos.CuentasDatosSeccionApagadaDetalle.T(r.Context(), sectionName(r.Context(), sec)))
}

// sectionName es el nombre de una sección en el idioma de ctx.
func sectionName(ctx context.Context, sec secciones.Section) string {
	if sec == secciones.Discussions {
		return textos.CuentasDatosDiscusiones.T(ctx)
	}
	return sec.NameIn(ctx)
}

// subjectOff dice si un asunto de la conversación (un comentario de un issue, de la wiki…) es de una sección apagada. Las
// rutas de comentarios no llevan la sección en la dirección.
func subjectOff(ref vbase.ProjectRef, kind string) bool {
	_, off := secciones.FirstOff(ref.Project, secciones.ForSubject(kind))
	return off
}

// discussionsLocked dice si las discusiones se ven y no admiten escritura: la página no ofrece escribir.
func discussionsLocked(p store.Project) bool { return secciones.ReadOnly(p, secciones.Discussions) }
