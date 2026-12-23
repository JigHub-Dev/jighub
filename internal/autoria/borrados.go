package autoria

// Los archivos que ya no están: qué cambio los borró y por qué, y si en realidad se movieron
// (docs/diseno/HISTORIA-Y-ARBOL.md). Sale de path_current, que guarda una fila por ruta aunque se haya borrado.

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/jigd"
)

const (
	// MaxDeletedSkip es hasta dónde se pagina la lista de borrados.
	MaxDeletedSkip = 10_000
	// maxMoveDiffs son los cambios de una página a los que se pregunta si lo que borraron se movió.
	maxMoveDiffs = 8
	// MaxDeletedFind es lo más largo que se busca en las rutas borradas.
	MaxDeletedFind = 200
)

// DeletedFile es un archivo que el cambio @Tx borró (o movió a MovedTo).
type DeletedFile struct {
	Path                 string
	Tx                   uint64
	Agent, Human, Motive string
	At                   time.Time
	MovedTo              string
}

// La carpeta under («» es todo) o el archivo de ese nombre. El rango «ruta/» … «ruta0» es lo de dentro de una carpeta.
const deletedSQL = `SELECT c.path, c.tx, i.agent, coalesce(i.human, ''), i.motive, i.landed_at
FROM path_current c JOIN trunk_index i ON i.project_id = c.project_id AND i.tx = c.tx
WHERE c.project_id = $1 AND NOT c.live AND c.tx <= $2
  AND ($3 = '' OR c.path = $3 OR (c.path ~>=~ ($3 || '/') AND c.path ~<~ ($3 || '0')))
  AND ($6 = '' OR strpos(lower(c.path), lower($6)) > 0)
ORDER BY c.tx DESC, c.path OFFSET $4 LIMIT $5`

// DeletedFiles son los archivos borrados de under que siguen sin existir, del borrado más nuevo al más viejo; con find, solo
// los que lo llevan en la ruta, sin mirar mayúsculas. more dice que
// hay más a partir de skip+len(files). El proyecto ya está autorizado y ctx lleva su organización.
func DeletedFiles(ctx context.Context, db querier, project uuid.UUID, under, find string, upTo int64, skip, limit int) (files []DeletedFile, more bool, err error) {
	rows, err := db.Query(ctx, deletedSQL, project, upTo, under, skip, limit+1, find)
	if err != nil {
		return nil, false, err
	}
	files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (DeletedFile, error) {
		var f DeletedFile
		var tx int64
		var at *time.Time
		err := row.Scan(&f.Path, &tx, &f.Agent, &f.Human, &f.Motive, &at)
		f.Tx = uint64(tx)
		if at != nil {
			f.At = *at
		}
		return f, err
	})
	if err != nil {
		return nil, false, err
	}
	if len(files) > limit {
		return files[:limit], true, nil
	}
	return files, false, nil
}

// MarkMoved pone a cada archivo borrado adónde fue, si su cambio lo renombró: el índice guarda un renombre como un borrado y
// un alta, así que se pregunta a jig. Mira como mucho maxMoveDiffs cambios, los primeros de la lista, y lo que no se pueda
// leer se queda sin decirlo.
func MarkMoved(ctx context.Context, files []DeletedFile, diff func(ctx context.Context, tx uint64) (jigd.Diff, error)) {
	moves := map[uint64]map[string]string{}
	for i := range files {
		tx := files[i].Tx
		m, seen := moves[tx]
		if !seen {
			if len(moves) == maxMoveDiffs || ctx.Err() != nil {
				continue
			}
			m = map[string]string{}
			if d, err := diff(ctx, tx); err == nil {
				for _, f := range d.Files {
					if f.Op == "rename" {
						m[f.OldPath] = f.Path
					}
				}
			}
			moves[tx] = m
		}
		files[i].MovedTo = m[files[i].Path]
	}
}
