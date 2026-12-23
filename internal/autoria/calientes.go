package autoria

// Lo que más cambia: los archivos de la punta que más cambios recibieron en una ventana, con cuántos agentes los tocaron y
// cuántas veces hubo que revertir (docs/diseno/HISTORIA-Y-ARBOL.md). En un tronco con muchos agentes es dónde se cruzan.

import (
	"context"
	"time"

	"github.com/google/uuid"
)

const (
	// MaxHotDays es la ventana más larga que se mira.
	MaxHotDays = 365
	// MaxHotFiles son los archivos que se pueden pedir de una vez.
	MaxHotFiles = 100
	// hotTxWindow es cuántos @N hacia atrás se miran como mucho, para que la cuenta no crezca con la historia.
	hotTxWindow = 20000
)

// HotFile es un archivo que cambia mucho.
type HotFile struct {
	Path                     string
	Changes, Agents, Reverts int
	LastTx                   uint64
}

const hotSQL = `SELECT t.path, count(*)::int, count(DISTINCT i.agent)::int, count(*) FILTER (WHERE i.kind = 'revert')::int, max(t.tx)
FROM trunk_index i
JOIN path_touch t ON t.project_id = i.project_id AND t.tx = i.tx
WHERE i.project_id = $1 AND i.landed_at >= $2 AND i.tx <= $3 AND i.tx > $3 - $6 AND i.kind <> 'import'
  AND ($4 = '' OR (t.path ~>=~ $4 AND t.path ~<~ (left($4, -1) || '0')))
  AND EXISTS (SELECT 1 FROM path_current c WHERE c.project_id = i.project_id AND c.path = t.path AND c.live)
GROUP BY t.path ORDER BY 2 DESC, 3 DESC, t.path LIMIT $5`

// HotFiles son los archivos de under («» es todo el proyecto) con más cambios desde since, mirando hasta upTo. Solo los que
// siguen existiendo; una importación no cuenta como cambio. El proyecto ya está autorizado y ctx lleva su organización.
func HotFiles(ctx context.Context, db querier, project uuid.UUID, under string, since time.Time, upTo uint64, limit int) ([]HotFile, error) {
	prefix := ""
	if under != "" {
		prefix = under + "/"
	}
	rows, err := db.Query(ctx, hotSQL, project, since, int64(upTo), prefix, min(limit, MaxHotFiles+1), hotTxWindow)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HotFile
	for rows.Next() {
		var f HotFile
		var last int64
		if err := rows.Scan(&f.Path, &f.Changes, &f.Agents, &f.Reverts, &last); err != nil {
			return nil, err
		}
		f.LastTx = uint64(last)
		out = append(out, f)
	}
	return out, rows.Err()
}
