package web

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// Ocultar un proyecto, vaciar un perfil y retirar el diseño de una organización desde la cola de la instalación (internal/accounts/moderacion_acciones.go). Pide
// «confirma que eres tú».

func init() {
	auditLabels["moderation.project.hide"] = "Ocultó un proyecto por moderación"
	auditLabels["moderation.profile.blank"] = "Vació un perfil por moderación"
	auditLabels["moderation.writings.hide"] = "Ocultó lo que escribió una cuenta suspendida"
	auditLabels["moderation.org.design.blank"] = "Retiró el diseño de una organización por moderación"
	auditLabels["moderation.undo"] = "Deshizo una acción de moderación"
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST /moderacion/ocultar-proyecto", s.adminOnly(s.fresh(s.hideProjectPost)))
		g.HandleFunc("POST /moderacion/vaciar-perfil", s.adminOnly(s.fresh(s.blankProfilePost)))
		g.HandleFunc("POST /moderacion/vaciar-diseno", s.adminOnly(s.fresh(s.blankOrgDesignPost)))
		g.HandleFunc("POST /moderacion/acciones/{id}/deshacer", s.adminOnly(s.fresh(s.undoModerationPost)))
	})
}

// projectByAddress busca «organización/proyecto», con o sin la dirección de la instalación delante.
func (s *Server) projectByAddress(ctx context.Context, address string) (store.Project, bool) {
	_, path := s.localAddress(address)
	if path == "" {
		path = address
	}
	part := strings.Split(strings.Trim(strings.TrimSpace(path), "/"), "/")
	if len(part) < 2 {
		return store.Project{}, false
	}
	org, err := s.q.GetOrgBySlug(ctx, strings.ToLower(part[0]))
	if err != nil {
		return store.Project{}, false
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: strings.ToLower(part[1])})
	return p, err == nil
}

func (s *Server) hideProjectPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	p, ok := s.projectByAddress(r.Context(), formVal(r, "proyecto"))
	if !ok {
		s.finish(w, r, "/moderacion", errString("No encontramos ese proyecto. Escríbelo como organización/proyecto."), "")
		return
	}
	err := s.accounts.HideProject(r.Context(), c, p, formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, "Proyecto oculto: quedó en privado y no se puede volver a abrir hasta que lo deshagas.")
}

func (s *Server) blankProfilePost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	u, err := s.accounts.BlankProfile(r.Context(), c, formVal(r, "cuenta"), formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, "Perfil de @"+u.Handle+" vaciado. Lo que había se guarda y vuelve si lo deshaces.")
}

func (s *Server) blankOrgDesignPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	org, err := s.accounts.BlankOrgDesign(r.Context(), c, formVal(r, "organizacion"), formVal(r, "motivo"))
	s.finish(w, r, "/moderacion", err, "Diseño de "+org.Slug+" retirado. Se guarda y vuelve si lo deshaces.")
}

func (s *Server) undoModerationPost(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.finish(w, r, "/moderacion", s.accounts.UndoModeration(r.Context(), c, id), "Acción deshecha.")
}
