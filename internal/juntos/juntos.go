// Package juntos dice qué archivos suelen cambiar junto con uno o varios (docs/diseno/CAMBIAN-JUNTOS.md). En jig cada land es el
// trabajo entero de una tarea, así que lo que entra a la vez dice qué más hay que mirar al tocar un archivo. Sale del índice
// de rutas de principal: no lee contenidos.
package juntos

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// DB es lo que hace falta de la base.
type DB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

const (
	// MaxChanges son los últimos cambios de cada archivo que se miran; MaxPaths, cuántos archivos a la vez.
	MaxChanges = 100
	MaxPaths   = 40
	// MaxSpread: un cambio que toca más archivos (un import, un formateo entero) no dice que vayan juntos.
	MaxSpread = 40
)

// Query es por qué archivos se pregunta.
type Query struct {
	Project uuid.UUID
	Paths   []string // no salen en la respuesta; como mucho MaxPaths
	Tx      uint64   // hasta qué @N se mira la historia
	Min     int      // coincidencias que hacen costumbre (nunca menos de 2)
	Share   int      // y en qué parte, de 0 a 100, de los cambios del archivo con el que va
	Limit   int
}

// File es un archivo que suele ir con alguno de los preguntados.
type File struct {
	Path     string
	With     string // con cuál
	Together int    // en cuántos de los cambios de With
	Of       int    // cuántos cambios de With se miraron
	LastTx   uint64 // el último en que coincidieron
}

// Result son los que más, y sobre cuántos cambios se calculó.
type Result struct {
	Changes int
	Files   []File
}

// Una fila como mínimo, con la cuenta de cambios aunque nada coincida. Solo salen los archivos que existen hoy, y de cada uno
// el preguntado con el que más va.
const companions = `WITH mine AS (
	SELECT s.src, x.tx FROM unnest($2::text[]) AS s(src)
	CROSS JOIN LATERAL (SELECT t.tx FROM path_touch t JOIN trunk_index i ON i.project_id = t.project_id AND i.tx = t.tx
		WHERE t.project_id = $1 AND t.path = s.src AND t.tx <= $3 AND i.files <= $4 ORDER BY t.tx DESC LIMIT $5) x
), totals AS (
	SELECT src, count(*) AS total FROM mine GROUP BY src
), pairs AS (
	SELECT o.path, m.src, count(*) AS together, max(o.tx) AS last_tx
	FROM mine m JOIN path_touch o ON o.project_id = $1 AND o.tx = m.tx AND o.path <> ALL($2::text[])
	GROUP BY o.path, m.src HAVING count(*) >= $6
), best AS (
	SELECT DISTINCT ON (p.path) p.path, p.src, p.together, t.total, p.last_tx FROM pairs p
	JOIN totals t ON t.src = p.src
	JOIN path_current c ON c.project_id = $1 AND c.path = p.path AND c.live
	WHERE p.together * 100 >= t.total * $7
	ORDER BY p.path, p.together::float8 / t.total DESC, p.together DESC
)
SELECT n.changes, b.path, b.src, b.together, b.total, b.last_tx
FROM (SELECT count(DISTINCT tx) AS changes FROM mine) n
LEFT JOIN LATERAL (SELECT * FROM best ORDER BY together DESC, last_tx DESC, path LIMIT $8) b ON true
ORDER BY b.together DESC, b.last_tx DESC, b.path`

// With son los archivos que más han cambiado junto con q.Paths. Quien llama ya comprobó que puede leer el proyecto, puso su
// organización en ctx y dejó el índice de rutas al día.
func With(ctx context.Context, db DB, q Query) (Result, error) {
	var res Result
	paths := q.Paths[:min(len(q.Paths), MaxPaths)]
	if len(paths) == 0 {
		return res, nil
	}
	rows, err := db.Query(ctx, companions, q.Project, paths, int64(q.Tx), MaxSpread, MaxChanges, max(q.Min, 2), q.Share, q.Limit)
	if err != nil {
		return res, err
	}
	defer rows.Close()
	for rows.Next() {
		var changes int64
		var path, with *string
		var together, of, last *int64
		if err := rows.Scan(&changes, &path, &with, &together, &of, &last); err != nil {
			return res, err
		}
		res.Changes = int(changes)
		if path != nil {
			res.Files = append(res.Files, File{Path: *path, With: *with, Together: int(*together), Of: int(*of), LastTx: uint64(*last)})
		}
	}
	return res, rows.Err()
}
