package symbols

// Los usos de un nombre en archivos que comparten carpeta se leen de una vez: la carpeta se lista, para saber las huellas, y los
// contenidos se piden juntos (jigd.Blobs). Lo que no salga así (carpeta de un solo archivo, huella de otra versión, fallo de
// jig) se lee de uno en uno.

import (
	"context"
	"path"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// RefMemo recuerda lo hallado en cada versión de archivo, que no cambia. Has dice si ya está; Keep lo da y, si falta, lo
// calcula con read.
type RefMemo interface {
	Has(f RefFile) bool
	Keep(f RefFile, read func(context.Context) (Uses, error)) (Uses, error)
}

// usosPorTandas busca name en los archivos de files que comparten carpeta y entrega a done lo de cada uno, según lo lee: solo
// hay una tanda de contenidos en la memoria a la vez.
func (s *Service) usosPorTandas(ctx context.Context, p store.Project, tx uint64, files []RefFile, name string, keep bool, done func(RefFile, Uses)) {
	var dirs []string
	enDir := map[string][]RefFile{}
	for _, f := range files {
		dir := path.Dir(f.Path)
		if dir == "." {
			dir = ""
		}
		if len(enDir[dir]) == 0 {
			dirs = append(dirs, dir)
		}
		enDir[dir] = append(enDir[dir], f)
	}
	// Si se guarda, lo empezado se termina aunque quien pregunta tenga un plazo corto: vale para la vez siguiente.
	lctx := ctx
	if keep {
		var stop context.CancelFunc
		lctx, stop = context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer stop()
	}
	var want []RefFile
	var hashes []string
	var sizes []int64
	for _, dir := range dirs {
		if len(enDir[dir]) < 2 || ctx.Err() != nil {
			continue
		}
		tree, err := s.JD.Tree(lctx, p.JigdProject, tx, dir)
		if err != nil {
			continue
		}
		entries := make(map[string]jigd.TreeEntry, len(tree.Entries))
		for _, e := range tree.Entries {
			entries[e.Path] = e
		}
		for _, f := range enDir[dir] {
			// El contenido de @tx solo vale si es el de la versión que dice el índice.
			if e := entries[f.Path]; e.Kind == "file" && e.Hash != nil && e.LastTx == f.Tx && e.Size <= MaxBytes {
				want, hashes, sizes = append(want, f), append(hashes, *e.Hash), append(sizes, e.Size)
			}
		}
	}
	for len(want) > 0 && ctx.Err() == nil {
		k := jigd.Tanda(len(want), func(i int) int64 { return sizes[i] })
		data, err := s.JD.Blobs(lctx, p.JigdProject, tx, hashes[:k])
		if err != nil {
			return
		}
		for i, f := range want[:k] {
			b, ok := data[hashes[i]]
			if !ok {
				continue
			}
			if uses, err := occurrencesChecked(f.Lang, b, name); err == nil {
				done(f, uses)
			}
		}
		want, hashes, sizes = want[k:], hashes[k:], sizes[k:]
	}
}
