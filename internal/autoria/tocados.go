package autoria

// Qué archivos de una ruta tocó cada cambio de una página de la historia (docs/diseno/HISTORIA-Y-ARBOL.md): una sola
// consulta al índice de rutas para todos los @N a la vez.

import (
	"context"

	"github.com/google/uuid"
)

// Touch es un archivo que un cambio tocó: op es add, modify o delete.
type Touch struct {
	Path, Op string
}

// Touched son los primeros archivos que un cambio tocó en la ruta, y cuántos tocó en total.
type Touched struct {
	Paths []Touch
	Total int
}

const touchedSQL = `SELECT tx, path, op, total FROM (
  SELECT tx, path, op, count(*) OVER (PARTITION BY tx) AS total, row_number() OVER (PARTITION BY tx ORDER BY path) AS n
  FROM path_touch
  WHERE project_id = $1 AND tx = ANY($2::bigint[])
    AND ($3 = '' OR path = $3 OR (path ~>=~ ($3 || '/') AND path ~<~ ($3 || '0')))
) t WHERE n <= $4 ORDER BY tx DESC, path`

// TouchedPaths son, de cada cambio de txs, los archivos que tocó dentro de under («» es todo el proyecto), per como mucho.
// El proyecto ya está autorizado y ctx lleva su organización.
func TouchedPaths(ctx context.Context, db querier, project uuid.UUID, txs []int64, under string, per int) (map[uint64]Touched, error) {
	out := map[uint64]Touched{}
	if len(txs) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, touchedSQL, project, txs, under, per)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var tx int64
		var t Touch
		var total int
		if err := rows.Scan(&tx, &t.Path, &t.Op, &total); err != nil {
			return nil, err
		}
		got := out[uint64(tx)]
		got.Paths, got.Total = append(got.Paths, t), total
		out[uint64(tx)] = got
	}
	return out, rows.Err()
}
