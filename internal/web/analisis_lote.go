package web

import (
	"errors"
	"log/slog"
	"net/http"

	"jighub/internal/analysis"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"

	"github.com/google/uuid"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	flashTexts["analisis-lote"] = [2]string{"ok", textos.CodigoAnalisisFlashLote.En(idioma.ES)}
	flashTexts["analisis-marca"] = [2]string{"aviso", textos.CodigoAnalisisFlashMarca.En(idioma.ES)}
}

func (s *Server) analysisDismissMany(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	if !s.formOrFail(w, r) {
		return
	}
	ids := []uuid.UUID{}
	for _, v := range r.PostForm["id"] {
		id, err := uuid.Parse(v)
		if err != nil {
			s.notFound(w, r)
			return
		}
		ids = append(ids, id)
	}
	code := "analisis-lote"
	_, err := s.analysis.DismissMany(r.Context(), ref.Project, ids, actorOf(&u), r.FormValue("categoria"), r.FormValue("motivo"), clientIP(r))
	switch {
	case err == nil:
	case errors.Is(err, analysis.ErrBatch):
		code = "analisis-marca"
	case errors.Is(err, analysis.ErrReason), errors.Is(err, analysis.ErrCause):
		code = "analisis-motivo"
	case errors.Is(err, analysis.ErrState), errors.Is(err, analysis.ErrNotFound):
		code = "analisis-estado"
	case errors.Is(err, analysis.ErrLimit):
		code = "analisis-tope"
	default:
		slog.ErrorContext(r.Context(), "análisis: no se pudo descartar en lote", "proyecto", ref.Project.Slug, "error", err)
		code = "no-guardado"
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/analisis", http.StatusSeeOther)
}
