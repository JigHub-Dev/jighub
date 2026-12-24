package symbols

import (
	"context"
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
	out := ResolveImports(from, data, s.tree(ctx, p, tx, &failed))
	return out, failed
}

// tree es el árbol de @tx (del tronco que diga ctx); en failed queda el último fallo de jig que no sea «no existe».
// Lo que hay en una ruta se mira en la lista de su carpeta, pedida una vez: preguntando ruta por ruta, la primera vez que se
// abría un archivo con muchas importaciones eran cientos de llamadas a jig (una por importación, y dos si es una carpeta).
func (s *Service) tree(ctx context.Context, p store.Project, tx uint64, failed *error) Tree {
	listed := map[string]map[string]string{}
	list := func(dir string) map[string]string {
		kinds, ok := listed[dir]
		if ok {
			return kinds
		}
		kinds = map[string]string{}
		t, err := s.JD.Tree(ctx, p.JigdProject, tx, dir)
		if err != nil && !jigd.IsNotFound(err) && !jigd.IsUnsupportedFile(err) {
			*failed = err
		}
		for _, e := range t.Entries {
			switch e.Kind { // un enlace simbólico no se sigue
			case "dir":
				kinds[e.Name] = StatDir
			case "file":
				kinds[e.Name] = StatFile
			}
		}
		listed[dir] = kinds
		return kinds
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
			b, _, err := s.JD.ReadFile(ctx, p.JigdProject, tx, at, maxGoMod)
			if err != nil {
				*failed = err
			}
			return b
		},
	}
}

// aliasSource da lo que cada archivo que llama trae por alias, con el árbol de @tx. Lo preguntado se recuerda, que los archivos
// comparten tsconfig; quien llama los mira de uno en uno.
func (s *Service) aliasSource(p store.Project, tx uint64, trunk string) func(context.Context, string, []byte) []fromImport {
	if s.JD == nil {
		return nil
	}
	stats, files := map[string]string{}, map[string][]byte{}
	return func(ctx context.Context, file string, data []byte) []fromImport {
		if trunk != "" {
			ctx = jigd.WithTrunk(ctx, trunk)
		}
		var failed error
		t := s.tree(ctx, p, tx, &failed)
		return aliasImports(file, data, remembered(stats, t.Stat), remembered(files, t.Read))
	}
}

func remembered[V any](seen map[string]V, ask func(string) V) func(string) V {
	return func(at string) V {
		v, ok := seen[at]
		if !ok {
			v = ask(at)
			seen[at] = v
		}
		return v
	}
}
