package autoria

// Cómo se llamaba antes un archivo. El índice de rutas guarda un renombre como un alta y un borrado: en el @N del alta se le
// pregunta a jig de dónde venía, y se sigue por el nombre de antes.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// MaxRenames es cuántos renombres se siguen hacia atrás.
const MaxRenames = 10

// Rename es un cambio de nombre: en @Tx, From pasó a llamarse To.
type Rename struct {
	Tx       uint64
	From, To string
}

// TouchReader es lo que se lee del índice de rutas.
type TouchReader interface {
	FileHistory(ctx context.Context, arg store.FileHistoryParams) ([]store.FileHistoryRow, error)
}

// FormerNames sigue hacia atrás desde upTo los renombres de path (solo principal), del más nuevo al más viejo. diff es el diff
// de un archivo en un @N.
func FormerNames(ctx context.Context, q TouchReader, project uuid.UUID, path string, upTo uint64,
	diff func(ctx context.Context, tx uint64, path string) (jigd.Diff, error)) ([]Rename, error) {
	var out []Rename
	for len(out) < MaxRenames && upTo > 0 {
		hist, err := q.FileHistory(ctx, store.FileHistoryParams{ProjectID: project, Path: path, Tx: int64(upTo), Limit: 1000})
		if err != nil {
			return nil, err
		}
		var added uint64
		for _, h := range hist { // del más nuevo al más viejo: el alta de lo que hoy hay en esa ruta
			if h.Op == "add" {
				added = uint64(h.Tx)
				break
			}
		}
		if added == 0 {
			return out, nil
		}
		d, err := diff(ctx, added, path)
		if err != nil {
			return out, err
		}
		from := ""
		for _, f := range d.Files {
			if f.Path == path && f.Op == "rename" {
				from = f.OldPath
			}
		}
		if from == "" {
			return out, nil
		}
		out = append(out, Rename{Tx: added, From: from, To: path})
		path, upTo = from, added-1
	}
	return out, nil
}
