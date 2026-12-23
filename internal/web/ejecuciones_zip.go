package web

import (
	"archive/zip"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"

	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// zipEntryName es el nombre dentro del zip de un archivo que dejó una ejecución: relativo, sin «..» y sin repetir. El nombre lo
// puso la orden, así que no vale para escribir fuera de donde se descomprima.
func zipEntryName(used map[string]bool, name string) string {
	name = strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(strings.ToValidUTF8(name, "_"), `\`, "/")), "/")
	name = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7F || r == ':' {
			return '_'
		}
		return r
	}, name)
	if name == "" {
		name = "archivo"
	}
	ext := path.Ext(name)
	for i, stem := 2, strings.TrimSuffix(name, ext); used[strings.ToLower(name)]; i++ {
		name = stem + "-" + strconv.Itoa(i) + ext
	}
	used[strings.ToLower(name)] = true
	return name
}

// taskRunZip baja juntos los archivos de una ejecución. Van sin comprimir: son hasta 100 MB y no se gasta procesador en ellos.
func (s *Server) taskRunZip(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if _, ok := s.taskMember(w, r, ref, u); !ok {
		return
	}
	run, ok := s.taskRunOf(w, r, ref)
	if !ok {
		return
	}
	files, err := s.TaskRuns().Files(r.Context(), run)
	if err != nil {
		slog.ErrorContext(r.Context(), "tareas: no se pudo listar los archivos", "ejecución", run.ID, "error", err)
		s.notFound(w, r)
		return
	}
	if len(files) == 0 {
		s.notFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "archivos-" + run.ID.String() + ".zip"}))
	if r.Method == http.MethodHead {
		return
	}
	// Si algo falla a medias, la conexión se corta: un zip sin su índice no pasa por entero.
	abort := func(err error) {
		slog.WarnContext(r.Context(), "tareas: el zip de los archivos se cortó", "ejecución", run.ID, "error", err)
		panic(http.ErrAbortHandler)
	}
	z := zip.NewWriter(w)
	used := map[string]bool{}
	for _, row := range files {
		f, info, err := s.TaskRuns().OpenFile(r.Context(), ref.Project, run, row.ID)
		if err != nil {
			abort(err)
		}
		out, err := z.CreateHeader(&zip.FileHeader{Name: zipEntryName(used, info.Path), Method: zip.Store, Modified: info.CreatedAt.Time})
		if err == nil {
			_, err = io.Copy(out, f)
		}
		_ = f.Close()
		if err != nil {
			abort(err)
		}
	}
	if err := z.Close(); err != nil {
		abort(err)
	}
}
