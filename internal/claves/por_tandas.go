package claves

import (
	"context"
	"path"

	"jighub/internal/jigd"
)

// Los archivos de un @N grande se leen por tandas (`trunk_blobs`). `show` no da la huella de cada cambio, así que se saca de
// `tree`, una llamada por carpeta.
// SIMPLIFICAR cuando `show` dé el `hash` de cada cambio (encargado a jig): sobran folders y folder, y basta pedir Blobs
// con la huella que trae el cambio.

// aheadFrom es a partir de cuántos cambios compensa: con pocos, leerlos uno a uno son menos llamadas.
const aheadFrom = 8

type ahead struct {
	until   string // la última ruta ya pedida
	data    map[string][]byte
	folders map[string]map[string]string // carpeta -> ruta -> huella
}

// fill lee por adelantado los primeros de rest que se van a mirar, como mucho limit. Lo que no consiga se lee luego uno a uno;
// solo devuelve el error que dice que jig está al tope o que el plazo venció.
func (a *ahead) fill(ctx context.Context, jd *jigd.Client, project string, tx uint64, rest []jigd.Change, limit int) error {
	if a.folders == nil {
		a.folders = map[string]map[string]string{}
	}
	a.data = map[string][]byte{}
	var paths, hashes []string
	var size int64
	for _, ch := range rest {
		if ch.Op == "delete" || SkipPath(ch.Path) || ch.Size > MaxFile {
			a.until = ch.Path
			continue
		}
		if len(paths) >= limit || len(paths) > 0 && size+ch.Size > jigd.BlobsBytesPerCall {
			break
		}
		a.until = ch.Path
		hash, err := a.folder(ctx, jd, project, tx, ch.Path)
		if err != nil {
			return a.fatal(ctx, err)
		}
		if hash != "" {
			paths, hashes, size = append(paths, ch.Path), append(hashes, hash), size+ch.Size
		}
	}
	if len(hashes) == 0 {
		return nil
	}
	got, err := jd.Blobs(ctx, project, tx, hashes)
	if err != nil {
		return a.fatal(ctx, err)
	}
	for i, p := range paths {
		if data, ok := got[hashes[i]]; ok {
			a.data[p] = data
		}
	}
	return nil
}

func (a *ahead) fatal(ctx context.Context, err error) error {
	if _, limited := jigd.Limited(err); limited || ctx.Err() != nil {
		return err
	}
	return nil
}

// folder da la huella de un archivo según la lista de su carpeta, que pide una vez.
func (a *ahead) folder(ctx context.Context, jd *jigd.Client, project string, tx uint64, file string) (string, error) {
	dir := path.Dir(file)
	if dir == "." {
		dir = ""
	}
	entries, ok := a.folders[dir]
	if !ok {
		entries = map[string]string{}
		var tree jigd.Tree
		err := jigd.Paced(ctx, func() (err error) {
			tree, err = jd.Tree(ctx, project, tx, dir)
			return err
		})
		if err != nil {
			if _, limited := jigd.Limited(err); limited || ctx.Err() != nil {
				return "", err
			}
		}
		for _, e := range tree.Entries {
			if e.Hash != nil {
				entries[e.Path] = *e.Hash
			}
		}
		a.folders[dir] = entries
	}
	return entries[file], nil
}
