package cargar

// De qué es cada cambio (programa, pruebas o documentación), por los archivos que tocó según el índice de rutas.

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/autoria"
	"jighub/internal/resumenrev"
)

// zonaPaths es cuántos archivos de un cambio se miran para decir de qué es.
const zonaPaths = 500

// ChangeAreas dice de cada @N de principal de txs si toca el programa, solo pruebas o solo documentación. No sale el que
// todavía no está en el índice de rutas, ni el que tocó más archivos de los que se miran sin que ninguno de ellos sea del
// programa. El proyecto ya está autorizado y ctx lleva su organización.
func ChangeAreas(ctx context.Context, db interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, project uuid.UUID, txs []int64) (map[uint64]string, error) {
	found, err := autoria.TouchedPaths(ctx, db, project, txs, "", zonaPaths)
	if err != nil {
		return nil, err
	}
	out := make(map[uint64]string, len(found))
	for tx, t := range found {
		paths := make([]string, len(t.Paths))
		for i, f := range t.Paths {
			paths[i] = f.Path
		}
		area := resumenrev.AreaOf(paths)
		if area != resumenrev.AreaProgram && t.Total > len(t.Paths) {
			continue
		}
		out[tx] = area
	}
	return out, nil
}
