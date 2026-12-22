package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Archivos vistos por persona en la pestaña Archivos de un cambio. Es personal (nadie más lo ve) y no avisa a la página en
// vivo de nadie: ver pulseWrite.

func fileHash(f jigd.FileDiff) string {
	return review.DiffHash(review.FileDiff{Op: f.Op, Path: f.Path, OldPath: f.OldPath, Note: f.Note, Added: f.Added, Removed: f.Removed, Binary: f.Binary, Diff: f.Diff})
}

// changeDiff es el diff de un @N como lo entrega diff.json (misma caché): todos los archivos, texto solo de los primeros. El hash
// de «visto» sale de aquí, así que la lista de la isla y lo que se guarda coinciden; el diff de un @N no cambia.
func (s *Server) changeDiff(ctx context.Context, ref ProjectRef, tx uint64) (jigd.Diff, error) {
	return memo(s.cache, "diff:"+jigKey(ref.Project)+":"+strconv.FormatUint(tx, 10), forever, func() (jigd.Diff, error) {
		return s.jd.DiffLight(ctx, ref.Project.JigdProject, tx, "")
	})
}

// fileDiff es el diff completo de un archivo de un @N.
func (s *Server) fileDiff(ctx context.Context, ref ProjectRef, tx uint64, path string) (jigd.Diff, error) {
	return memo(s.cache, "difff:"+jigKey(ref.Project)+":"+strconv.FormatUint(tx, 10)+":"+path, forever, func() (jigd.Diff, error) {
		return s.jd.DiffPath(ctx, ref.Project.JigdProject, tx, path)
	})
}

// changeViewed entrega lo que quien mira marcó como visto en un @N (ruta → hash del diff que vio) y si puede marcar. Sin
// sesión no hay nada que mostrar ni casilla.
func (s *Server) changeViewed(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	out := struct {
		CanMark bool              `json:"canMark"`
		Seen    map[string]string `json:"seen"`
	}{Seen: map[string]string{}}
	if u != nil && s.can(r.Context(), u, authz.ProjectComment, ref) {
		seen, err := s.reviews.Viewed(r.Context(), convProject(ref), u.ID, tx)
		if err != nil {
			s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "No pudimos leer lo que has visto."})
			return
		}
		out.CanMark, out.Seen = true, seen
	}
	s.writeJSON(w, http.StatusOK, out)
}

// postViewed marca o desmarca un archivo como visto: {path, seen}. El hash del diff lo calcula el servidor, no la isla.
func (s *Server) postViewed(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	tx, ok := parseTx(r)
	if !ok || !s.landExists(r.Context(), ref, tx) {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Ese cambio no existe."})
		return
	}
	var in struct {
		Path string `json:"path"`
		Seen bool   `json:"seen"`
	}
	if err := readInput(r, &in); err != nil || in.Path == "" {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Falta la ruta del archivo."})
		return
	}
	d, err := s.changeDiff(r.Context(), ref, tx)
	if err != nil {
		if jigd.IsNotFound(err) {
			s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Ese cambio no existe."})
			return
		}
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(r.Context(), "jig no pudo dar el diff.", err)})
		return
	}
	hash := ""
	for _, f := range d.Files {
		if f.Path == in.Path {
			hash = fileHash(f)
			break
		}
	}
	if hash == "" {
		s.writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "Ese archivo no está en el cambio."})
		return
	}
	if err := s.reviews.SetViewed(r.Context(), convProject(ref), u.ID, tx, in.Path, hash, in.Seen); err != nil {
		code := http.StatusInternalServerError
		if errors.Is(err, review.ErrBadPath) {
			code = http.StatusUnprocessableEntity
		}
		s.writeJSON(w, code, map[string]string{"error": "No pudimos guardar lo que has visto. Reintenta."})
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"path": in.Path, "seen": in.Seen, "hash": hash})
}

// filesTabCount es el contador de la pestaña Archivos: «23», o «3 de 23 vistos» si la persona ya marcó alguno. La isla del
// diff lo reescribe con la misma forma (web/src/islands/diff.jsx, textoVistos).
func filesTabCount(total, seen int) string {
	if seen <= 0 || total <= 0 {
		return strconv.Itoa(total)
	}
	if seen > total {
		seen = total
	}
	return strconv.Itoa(seen) + " de " + strconv.Itoa(total) + " vistos"
}
