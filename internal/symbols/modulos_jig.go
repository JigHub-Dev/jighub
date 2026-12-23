package symbols

import (
	"context"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// maxGoMod es lo que se lee de un go.mod.
const maxGoMod = 64 << 10

// Imports resuelve las importaciones de from (con contenido data) contra el árbol de @tx. Con error, jig falló a medias y la
// lista puede tener menos destinos de los que hay: no hay que recordarla.
func (s *Service) Imports(ctx context.Context, p store.Project, tx uint64, from string, data []byte) ([]Import, error) {
	var failed error
	out := ResolveImports(from, data, Tree{
		Stat: func(at string) string {
			info, err := s.JD.Cat(ctx, p.JigdProject, tx, at)
			switch {
			case err != nil:
				if !jigd.IsNotFound(err) {
					failed = err
				}
				return ""
			case info.Kind == "dir":
				return StatDir
			case info.Target != "": // un enlace simbólico no se sigue
				return ""
			}
			return StatFile
		},
		Read: func(at string) []byte {
			b, _, err := s.JD.ReadFile(ctx, p.JigdProject, tx, at, maxGoMod)
			if err != nil {
				failed = err
			}
			return b
		},
	})
	return out, failed
}
