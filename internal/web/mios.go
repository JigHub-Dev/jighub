package web

// «Solo los tuyos» en el diff (web/src/islands/diff.jsx): qué archivos del cambio o de la propuesta son de quien mira según
// CODEOWNERS (proposals.OwnedPaths).

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

type mineJSON struct {
	Paths []string `json:"paths"`
}

// mineHref es data-mios: solo con sesión y con el servicio de propuestas.
func (s *Server) mineHref(u *store.User, base string) string {
	if u == nil || s.props == nil {
		return ""
	}
	return base + "/mios.json"
}

func (s *Server) writeMine(ctx context.Context, w http.ResponseWriter, p store.Project, tx uint64, user uuid.UUID, files []proposals.Change) {
	owned, err := s.props.OwnedPaths(ctx, p, tx, user, files)
	if err != nil {
		slog.ErrorContext(ctx, "codeowners: no se pudo saber qué archivos son suyos", "proyecto", p.Slug, "error", err)
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": textos.ProyectoVariosNoLeerCodeowners.T(ctx)})
		return
	}
	out := mineJSON{Paths: []string{}}
	out.Paths = append(out.Paths, owned.Paths...)
	s.writeJSON(w, http.StatusOK, out)
}

func (s *Server) propMineJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	pr, ok := s.propLoad(w, r, ref)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if u == nil || r.URL.Query().Get("v") != "" && r.URL.Query().Get("v") != strconv.Itoa(pr.Rev) {
		s.writeJSON(w, http.StatusOK, mineJSON{Paths: []string{}})
		return
	}
	files, err := s.props.Files(r.Context(), pr, pr.Rev)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.writeMine(jigd.WithTrunk(r.Context(), pr.Trunk), w, ref.Project, pr.BaseTx, u.ID, files)
}

func (s *Server) changeMineJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	if u == nil || s.props == nil {
		s.writeJSON(w, http.StatusOK, mineJSON{Paths: []string{}})
		return
	}
	d, err := s.changeDiff(r.Context(), ref, tx)
	if err != nil {
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": jigd.PlainIn(r.Context(), err)})
		return
	}
	files := make([]proposals.Change, 0, len(d.Files))
	for _, f := range d.Files {
		files = append(files, proposals.Change{Path: f.Path, OldPath: f.OldPath})
	}
	s.writeMine(r.Context(), w, ref.Project, tx, u.ID, files)
}
