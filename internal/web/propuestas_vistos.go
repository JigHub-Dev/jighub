package web

import (
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Archivos vistos en la pestaña Archivos de una propuesta: la misma casilla que la de un @N (vistos.go), pero lo guardado es
// la huella del contenido, así que una versión que cambia el archivo lo desmarca sola. v es la versión que se está mirando.

func versionQuery(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("v"))
	return n
}

// propViewed entrega lo que quien mira tiene visto (ruta → huella) y si puede marcar.
func (s *Server) propViewed(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	out := struct {
		CanMark bool              `json:"canMark"`
		Seen    map[string]string `json:"seen"`
	}{Seen: map[string]string{}}
	if u != nil && s.can(r.Context(), u, authz.ProjectComment, ref) {
		files, _, err := s.props.ViewedFiles(r.Context(), ref.Project, pr, versionQuery(r), u.ID)
		if err != nil {
			if proposals.IsUserError(err) {
				s.writeJSON(w, http.StatusNotFound, map[string]string{"error": proposals.Mensaje(r.Context(), err)})
				return
			}
			s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": textos.RevisionPropuestasNoLeimosLoVisto.T(r.Context())})
			return
		}
		out.CanMark = true
		for _, f := range files {
			if f.Viewed {
				out.Seen[f.Path] = f.Hash
			}
		}
	}
	s.writeJSON(w, http.StatusOK, out)
}

// propPostViewed marca o desmarca un archivo: {path, seen}. La huella la calcula el servidor.
func (s *Server) propPostViewed(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	var in struct {
		Path string `json:"path"`
		Seen bool   `json:"seen"`
	}
	if err := readInput(r, &in); err != nil || in.Path == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.RevisionPropuestasFaltaLaRuta.T(r.Context())})
		return
	}
	if err := s.props.MarkViewed(r.Context(), ref.Project, pr, versionQuery(r), u.ID, []string{in.Path}, false, in.Seen); err != nil {
		if proposals.IsUserError(err) {
			s.writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": proposals.Mensaje(r.Context(), err)})
			return
		}
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": textos.RevisionPropuestasNoGuardamosLoVisto.T(r.Context())})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"path": in.Path, "seen": in.Seen})
}
