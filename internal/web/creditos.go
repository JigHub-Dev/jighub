package web

// /{org}/{proyecto}/comunidad/gente/creditos.md: el archivo de créditos (community/creditos.go).

import (
	"log/slog"
	"mime"
	"net/http"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) creditsFile(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	md, err := s.com.CreditsMarkdown(r.Context(), actorOf(u), ref.Project, ref.Org.Slug+"/"+ref.Project.Slug)
	if err != nil {
		slog.ErrorContext(r.Context(), "créditos", "proyecto", ref.Project.ID, "error", err) // idioma: no
		s.fail(w, r, http.StatusServiceUnavailable, textos.ProyectoVariosNoArmarCreditos.T(r.Context()), textos.ProyectoVariosFalloBase.T(r.Context()))
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/markdown; charset=utf-8")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": community.CreditsFileName(ref.Project.Slug)}))
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(md))
}
