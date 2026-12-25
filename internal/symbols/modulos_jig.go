package symbols

import (
	"context"
	"errors"
	"path"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// maxGoMod es lo que se lee de un go.mod.
const maxGoMod = 64 << 10

// Imports resuelve las importaciones de from (con contenido data) contra el árbol de @tx. Con error, jig falló a medias y la
// lista puede tener menos destinos de los que hay: no hay que recordarla.
func (s *Service) Imports(ctx context.Context, p store.Project, tx uint64, from string, data []byte) ([]Import, error) {
	var failed error
	out := ResolveImports(from, data, s.tree(ctx, p, tx, newTreeSeen(), &failed))
	return out, failed
}

// treeSeen es lo ya preguntado a jig de un @N: cada carpeta se lista y cada archivo se lee una vez, con su fallo si lo hubo.
type treeSeen struct {
	dirs  map[string]seenDir
	files map[string]seenFile
}

type seenDir struct {
	kinds map[string]string
	err   error
}

type seenFile struct {
	data []byte
	err  error
}

func newTreeSeen() *treeSeen {
	return &treeSeen{dirs: map[string]seenDir{}, files: map[string]seenFile{}}
}

// closedAnswer dice si jig contestó que ahí no hay nada que leer (no existe, no es un archivo o pesa demasiado): repetir da lo
// mismo, así que lo resuelto sin ello se puede recordar.
func closedAnswer(err error) bool {
	var big *jigd.ContentTooLarge
	return jigd.IsNotFound(err) || jigd.IsUnsupportedFile(err) || errors.As(err, &big)
}

// tree es el árbol de @tx (del tronco que diga ctx); en failed queda el último fallo de jig que no sea una respuesta cerrada.
// Lo que hay en una ruta se mira en la lista de su carpeta, pedida una vez: preguntando ruta por ruta, la primera vez que se
// abría un archivo con muchas importaciones eran cientos de llamadas a jig (una por importación, y dos si es una carpeta).
func (s *Service) tree(ctx context.Context, p store.Project, tx uint64, seen *treeSeen, failed *error) Tree {
	note := func(err error) {
		if err != nil && !closedAnswer(err) {
			*failed = err
		}
	}
	list := func(dir string) map[string]string {
		d, ok := seen.dirs[dir]
		if !ok {
			var t jigd.Tree
			t, d.err = s.JD.Tree(ctx, p.JigdProject, tx, dir)
			d.kinds = map[string]string{}
			for _, e := range t.Entries {
				switch e.Kind { // un enlace simbólico no se sigue
				case "dir":
					d.kinds[e.Name] = StatDir
				case "file":
					d.kinds[e.Name] = StatFile
				}
			}
			seen.dirs[dir] = d
		}
		note(d.err)
		return d.kinds
	}
	return Tree{
		Stat: func(at string) string {
			if at == "" || at == "." {
				return StatDir
			}
			dir := path.Dir(at)
			if dir == "." {
				dir = ""
			}
			return list(dir)[path.Base(at)]
		},
		Read: func(at string) []byte {
			f, ok := seen.files[at]
			if !ok {
				f.data, _, f.err = s.JD.ReadFile(ctx, p.JigdProject, tx, at, maxGoMod)
				seen.files[at] = f
			}
			note(f.err)
			return f.data
		},
	}
}

// aliasSource da lo que cada archivo que llama trae por alias, con el árbol de @tx. Lo preguntado se recuerda, que los archivos
// comparten carpetas y tsconfig; quien llama los mira de uno en uno. Con error la lista puede estar a medias.
func (s *Service) aliasSource(p store.Project, tx uint64, trunk string) func(context.Context, string, []byte) ([]fromImport, error) {
	if s.JD == nil {
		return nil
	}
	seen := newTreeSeen()
	return func(ctx context.Context, file string, data []byte) ([]fromImport, error) {
		if trunk != "" {
			ctx = jigd.WithTrunk(ctx, trunk)
		}
		var failed error
		t := s.tree(ctx, p, tx, seen, &failed)
		out := aliasImports(file, data, t.Stat, t.Read)
		return out, failed
	}
}
