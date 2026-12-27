package web

// «Archivo entero» en un diff: de dónde saca la isla las líneas que el diff no trae (web/src/js/entero.js).

import (
	"net/http"
	"strconv"

	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// propWholeFile es el archivo como lo deja la versión actual de la propuesta, en texto plano. Quien llama ya comprobó que se
// ve la propuesta.
func (s *Server) propWholeFile(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, pr proposals.Proposal) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": textos.ProyectoVariosEntraVerEntero.T(r.Context())})
		return
	}
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil || file == "" || r.URL.Query().Get("v") != strconv.Itoa(pr.Rev) {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.ProyectoVariosVersionYaNoActual.T(r.Context())})
		return
	}
	ctx, release, err := s.props.ReserveSides(r.Context(), pr, 0)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	sides, found, err := s.props.FileSides(ctx, ref.Project, pr, file, proposals.CurrentLimits().FileBytes)
	switch {
	case err != nil:
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, textos.ProyectoVariosNoLeerArchivoProp.T(ctx), err)})
	case !found || sides.After == nil:
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.ProyectoVariosNoHayArchivo.T(ctx)})
	default:
		h := w.Header()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		_, _ = w.Write(sides.After)
	}
}
