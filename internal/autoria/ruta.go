package autoria

// A quién preguntar por un archivo o una carpeta: quién hizo los últimos cambios que lo tocaron
// (docs/diseno/QUIEN-HA-TRABAJADO.md). Sale del índice de rutas del tronco principal.

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	// MaxPathChanges son los cambios más nuevos de una ruta que se miran; MaxPathAuthors, quiénes se dan como mucho.
	MaxPathChanges = 1000
	MaxPathAuthors = 10
)

// PathAuthor es un agente, con la persona que había detrás, y lo que hizo en la ruta.
type PathAuthor struct {
	Agent, Human   string
	Changes        int
	LastTx, Looked int64 // Looked: cambios mirados entre todos
	LastAt         time.Time
	Path           string // solo trabajó con un nombre anterior del archivo: aquel; si no, vacío
}

type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// El rango «ruta/» … «ruta0» es lo de dentro de una carpeta y usa los índices (los paréntesis hacen falta: ~>=~ y ||
// tienen la misma precedencia). Las importaciones no cuentan: quien trae la historia no la escribió.
var pathAuthorsSQL = `WITH latest AS (
  SELECT ` + AgenteSQL("i") + ` AS agent, coalesce(i.human, '') AS human, i.tx, i.landed_at FROM trunk_index i
  WHERE i.project_id = $1 AND i.tx <= $2 AND i.kind <> 'import'
    AND EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = i.project_id AND t.tx = i.tx
        AND (t.path = $3 OR (t.path ~>=~ ($3 || '/') AND t.path ~<~ ($3 || '0'))))
  ORDER BY i.tx DESC LIMIT $4)
SELECT agent, human, count(*), max(tx), sum(count(*)) OVER ()::bigint, max(landed_at) FROM latest
GROUP BY agent, human ORDER BY count(*) DESC, max(tx) DESC LIMIT $5`

// PathAuthors son quienes más cambios hicieron en rel (un archivo o una carpeta) entre los MaxPathChanges más nuevos hasta upTo.
// El proyecto ya está autorizado y ctx lleva su organización.
func PathAuthors(ctx context.Context, db querier, project uuid.UUID, rel string, upTo int64) ([]PathAuthor, error) {
	rows, err := db.Query(ctx, pathAuthorsSQL, project, upTo, rel, MaxPathChanges, MaxPathAuthors)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (PathAuthor, error) {
		var a PathAuthor
		err := row.Scan(&a.Agent, &a.Human, &a.Changes, &a.LastTx, &a.Looked, &a.LastAt)
		return a, err
	})
}

// MergeAuthors suma a list quienes trabajaron en el archivo cuando se llamaba path, y deja los MaxPathAuthors con más cambios.
func MergeAuthors(list, before []PathAuthor, path string) []PathAuthor {
	for _, b := range before {
		i := slices.IndexFunc(list, func(a PathAuthor) bool { return a.Agent == b.Agent && a.Human == b.Human })
		if i < 0 {
			b.Path = path
			list = append(list, b)
			continue
		}
		list[i].Changes += b.Changes
		list[i].LastTx = max(list[i].LastTx, b.LastTx)
		if b.LastAt.After(list[i].LastAt) {
			list[i].LastAt = b.LastAt
		}
	}
	slices.SortStableFunc(list, func(a, b PathAuthor) int {
		return cmp.Or(cmp.Compare(b.Changes, a.Changes), cmp.Compare(b.LastTx, a.LastTx))
	})
	return list[:min(len(list), MaxPathAuthors)]
}

// MaxRecentChanges son los cambios que se dan como «lo que entró hace poco» en una ruta.
const MaxRecentChanges = 5

// RecentChange es un cambio de principal que tocó una ruta.
type RecentChange struct {
	Tx                  int64
	Kind, Agent, Motive string
	LandedAt            time.Time
}

var recentChangesSQL = `SELECT i.tx, i.kind, ` + AgenteSQL("i") + `, i.motive, i.landed_at FROM trunk_index i
WHERE i.project_id = $1 AND i.tx <= $2 AND i.kind <> 'import'
  AND EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = i.project_id AND t.tx = i.tx
      AND (t.path = $3 OR (t.path ~>=~ ($3 || '/') AND t.path ~<~ ($3 || '0'))))
ORDER BY i.tx DESC LIMIT $4`

// RecentChanges son los últimos cambios hasta upTo que tocaron rel, el más nuevo primero. El motivo va como se escribió: quien
// lo enseña le tapa las claves.
func RecentChanges(ctx context.Context, db querier, project uuid.UUID, rel string, upTo int64) ([]RecentChange, error) {
	rows, err := db.Query(ctx, recentChangesSQL, project, upTo, rel, MaxRecentChanges)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RecentChange, error) {
		var c RecentChange
		err := row.Scan(&c.Tx, &c.Kind, &c.Agent, &c.Motive, &c.LandedAt)
		return c, err
	})
}
