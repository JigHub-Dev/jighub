package releases

// Lo que las versiones ocupan en el disco de jighub (DataDir/releases/<proyecto>/<versión>): cuánto apartar antes de construir y
// cómo se borra lo que ya no es de nadie.

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/google/uuid"

	"jighub/internal/rls"
)

// MaxPerProject es cuántas versiones (con borradores) admite un proyecto: cada una guarda sus descargables.
const MaxPerProject = 200

// orphanAge es cuánto se deja una carpeta sin proyecto, o un archivo a medias, antes de barrerlo.
const orphanAge = 24 * time.Hour

// partName son los nombres de un archivo a medias: el de un adjunto («<id>.part») y el de un empaquetado («<nombre>.part-<cifras>»).
// Un proyecto o una etiqueta con «.part» en el nombre no convierte en temporales sus archivos terminados.
var partName = regexp.MustCompile(`\.part(-[0-9]+)?$`)

// packedSize es lo más que puede ocupar un empaquetado de ese árbol: el contenido sin comprimir más las cabeceras.
func packedSize(entries []entry) int64 {
	n := int64(64 << 10)
	for _, e := range entries {
		n += e.size + 2*int64(len(e.rel)) + 1024 // size de un enlace es lo que mide su destino
	}
	return n
}

// sizeOf es cuánto trae r, si lo dice; si no, limit.
func sizeOf(r io.Reader, limit int64) int64 {
	n := limit
	switch s := r.(type) {
	case interface{ SizeHint() int64 }:
		if h := s.SizeHint(); h > 0 {
			n = h
		}
	case interface{ Len() int }:
		n = int64(s.Len())
	}
	return max(min(n, limit), 1)
}

type hinted struct {
	io.Reader
	n int64
}

func (h hinted) SizeHint() int64 { return h.n }

// WithSize le dice a AddAttachment cuánto puede traer r como mucho, para apartar solo eso. n <= 0: no se sabe.
func WithSize(r io.Reader, n int64) io.Reader { return hinted{r, n} }

// RemoveProjectFiles borra del disco las versiones de un proyecto ya borrado. Solo toca DataDir/releases/<id>; si eso fuera un
// enlace, borra el enlace y no lo que apunta.
func (s *Service) RemoveProjectFiles(id uuid.UUID) {
	if s.dir == "" || id == uuid.Nil {
		return
	}
	if err := os.RemoveAll(filepath.Join(s.dir, "releases", id.String())); err != nil {
		slog.Warn("versiones: no se pudieron borrar los archivos de un proyecto borrado", "proyecto", id, "error", err)
	}
}

// SweepFiles borra lo que no es de nadie: las carpetas de proyectos que ya no existen (los borrados en cascada con su organización o
// su cuenta) y los archivos a medias que dejó un proceso cortado. Nunca sale de DataDir/releases ni sigue enlaces.
func (s *Service) SweepFiles(ctx context.Context) {
	if s.dir == "" {
		return
	}
	root := filepath.Join(s.dir, "releases")
	dirs, err := os.ReadDir(root)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("versiones: no se pudo mirar la carpeta de archivos", "error", err)
		}
		return
	}
	projects, err := s.q.ListAllProjects(rls.Maintenance(ctx, "barrer los archivos de proyectos que ya no existen")) // idioma: no (registro)
	// Ningún proyecto en la base: puede ser la base equivocada. No se borra nada.
	if err != nil || len(projects) == 0 {
		return
	}
	live := make(map[uuid.UUID]bool, len(projects))
	for _, p := range projects {
		live[p.ID] = true
	}
	old := s.now().Add(-orphanAge)
	for _, d := range dirs {
		id, err := uuid.Parse(d.Name())
		if err != nil || !d.IsDir() || d.Name() != id.String() {
			continue
		}
		path := filepath.Join(root, d.Name())
		if !live[id] {
			if info, err := d.Info(); err == nil && info.ModTime().Before(old) {
				s.RemoveProjectFiles(id)
			}
			continue
		}
		_ = filepath.WalkDir(path, func(file string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() || !partName.MatchString(e.Name()) {
				return nil
			}
			if info, err := e.Info(); err == nil && info.ModTime().Before(old) {
				_ = os.Remove(file)
			}
			return nil
		})
	}
}
