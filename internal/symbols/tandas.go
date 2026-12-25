package symbols

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path"
	"time"

	"jighub/internal/ajeno"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Un árbol grande se indexa por grupos: cada carpeta se lista una vez, para saber las huellas, y los contenidos se piden por
// tandas, a su turno (jigd.Paced y jigd.Blobs).

// tandaArchivos son las versiones que se toman del índice de rutas en cada vuelta.
const tandaArchivos = 100

// lote indexa las versiones de un @N sin repetir el listado de una carpeta entre vueltas.
type lote struct {
	s        *Service
	p        store.Project
	tx       uint64
	deadline time.Time
	carpetas map[string]map[string]jigd.TreeEntry
	// sinAnalizar son los que no se pudieron analizar: quedan pendientes y no se repiten en esta pasada.
	sinAnalizar map[string]bool
}

func (s *Service) nuevoLote(p store.Project, tx uint64, deadline time.Time) *lote {
	return &lote{s: s, p: p, tx: tx, deadline: deadline, carpetas: map[string]map[string]jigd.TreeEntry{},
		sinAnalizar: map[string]bool{}}
}

func (l *lote) acabado(ctx context.Context) bool {
	return ctx.Err() != nil || time.Now().After(l.deadline) || authz.DiskFull() // con el disco lleno no se guarda nada
}

// entrada es lo que `tree` dice de un archivo en @tx.
func (l *lote) entrada(ctx context.Context, file string) (jigd.TreeEntry, bool, error) {
	dir := path.Dir(file)
	if dir == "." {
		dir = ""
	}
	entries, ok := l.carpetas[dir]
	if !ok {
		var tree jigd.Tree
		err := jigd.Paced(ctx, func() (err error) {
			tree, err = l.s.JD.Tree(ctx, l.p.JigdProject, l.tx, dir)
			return err
		})
		if err != nil && !definitivo(err) {
			return jigd.TreeEntry{}, false, err
		}
		entries = make(map[string]jigd.TreeEntry, len(tree.Entries))
		for _, e := range tree.Entries {
			entries[e.Path] = e
		}
		l.carpetas[dir] = entries
	}
	e, found := entries[file]
	return e, found, nil
}

// definitivo dice si jig contestó que no puede y repetir daría lo mismo (no que esté ocupado ni un fallo de conexión).
func definitivo(err error) bool {
	return fileFault(err) || errors.Is(err, os.ErrNotExist)
}

// uno indexa una versión leyéndola sola: lo que no se pudo pedir por tandas.
func (l *lote) uno(ctx context.Context, f MissingFile) error {
	return jigd.Paced(ctx, func() error { return l.s.IndexFile(ctx, l.p, f.Path, f.Tx, f.Size) })
}

// indexar indexa files hasta acabar o agotar el plazo, y devuelve cuántas versiones quedaron apuntadas.
func (l *lote) indexar(ctx context.Context, files []MissingFile) (done int, err error) {
	var want []MissingFile
	var hashes []string
	apuntar := func(f MissingFile, err error) error {
		switch {
		case errors.Is(err, ajeno.ErrNoAnalizado):
			l.sinAnalizar[f.Path] = true
		case err != nil:
			return err
		default:
			done++
		}
		return nil
	}
	for _, f := range files {
		if l.acabado(ctx) {
			return done, nil
		}
		if l.sinAnalizar[f.Path] {
			continue
		}
		if f.Size > MaxBytes {
			if err := l.s.markSkipped(ctx, l.p, f.Path, f.Tx, "grande"); err != nil {
				return done, err
			}
			done++
			continue
		}
		e, found, err := l.entrada(ctx, f.Path)
		if err != nil {
			return done, err
		}
		if !found || e.Kind != "file" || e.Hash == nil {
			if err := apuntar(f, l.uno(ctx, f)); err != nil {
				return done, err
			}
			continue
		}
		want, hashes = append(want, f), append(hashes, *e.Hash)
	}
	for len(want) > 0 && !l.acabado(ctx) {
		k := jigd.Tanda(len(want), func(i int) int64 { return want[i].Size })
		data, err := l.s.JD.Blobs(ctx, l.p.JigdProject, l.tx, hashes[:k])
		if err != nil && !definitivo(err) {
			return done, err
		}
		for i, f := range want[:k] {
			if authz.DiskFull() {
				return done, nil
			}
			b, ok := data[hashes[i]]
			var fail error
			switch {
			case err != nil || !ok: // uno de la tanda no se puede leer: de uno en uno se aparta solo ese
				fail = l.uno(ctx, f)
			case bytes.IndexByte(b, 0) >= 0:
				fail = l.s.markSkipped(ctx, l.p, f.Path, f.Tx, "ilegible")
			default:
				fail = l.s.IndexContent(ctx, l.p, f.Path, f.Tx, b)
			}
			if err := apuntar(f, fail); err != nil {
				return done, err
			}
		}
		want, hashes = want[k:], hashes[k:]
	}
	return done, nil
}
