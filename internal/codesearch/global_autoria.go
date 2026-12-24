package codesearch

// Quién tocó cada archivo en la búsqueda entre proyectos: el filtro `agente:` y el último cambio junto a cada resultado. Sale
// del índice del tronco (trunk_index) del proyecto que ya se autorizó, con su organización fijada en el contexto.

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/autoria"
	"jighub/internal/tapado"
)

// authorChunk es de cuántos @N en cuántos se pregunta por su agente.
const authorChunk = 8192

// maxFileMotive es lo que se lee del motivo del último cambio de un archivo.
const maxFileMotive = 200

// FileChange es el último cambio que tocó un archivo.
type FileChange struct {
	Tx     uint64
	Agent  string
	Motive string // la primera línea
	At     time.Time
}

// byAuthor deja los archivos cuyo último cambio cumple agente: y -agente:. behind dice que hubo alguno que no se pudo comprobar
// porque su cambio aún no está en el índice del tronco: ese no se da por «de otro» en silencio.
func byAuthor(ctx context.Context, db DB, project uuid.UUID, filt Filters, files []File) (kept []File, behind bool, err error) {
	seen := map[int64]bool{}
	txs := []int64{}
	for _, f := range files {
		if tx := int64(f.LastTx); tx > 0 && !seen[tx] {
			seen[tx] = true
			txs = append(txs, tx)
		}
	}
	mine := map[uint64]bool{}
	for part := range slices.Chunk(txs, authorChunk) {
		rows, err := db.Query(ctx, `SELECT t.tx, t.agent, `+autoria.AgenteSQL("t")+` FROM trunk_index t WHERE t.project_id = $1 AND t.tx = ANY($2::bigint[])`,
			project, part)
		if err != nil {
			return nil, false, err
		}
		for rows.Next() {
			var tx int64
			var agent, author string
			if err := rows.Scan(&tx, &agent, &author); err != nil {
				rows.Close()
				return nil, false, err
			}
			mine[uint64(tx)] = filt.AuthorOK(agent, author)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, false, err
		}
	}
	for _, f := range files {
		switch is, known := mine[f.LastTx]; {
		case !known && f.LastTx > 0:
			behind = true
		case is:
			kept = append(kept, f)
		}
	}
	return kept, behind, nil
}

// lastChanges son las fichas de los últimos cambios de unos archivos ya hallados. Las que el índice no tiene no salen.
func lastChanges(ctx context.Context, db DB, project uuid.UUID, files []FileResult) (map[uint64]FileChange, error) {
	txs := []int64{}
	for _, f := range files {
		txs = append(txs, int64(f.LastTx))
	}
	rows, err := db.Query(ctx, `SELECT tx, agent, left(motive, $3), landed_at FROM trunk_index WHERE project_id = $1 AND tx = ANY($2::bigint[])`,
		project, txs, maxFileMotive+maxCutSecret)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uint64]FileChange{}
	for rows.Next() {
		var tx int64
		var c FileChange
		var at pgtype.Timestamptz
		if err := rows.Scan(&tx, &c.Agent, &c.Motive, &at); err != nil {
			return nil, err
		}
		c.Tx, c.At = uint64(tx), at.Time
		c.Motive, _, _ = strings.Cut(tapado.Para(ctx, project, c.Motive), "\n")
		c.Motive = cutRunes(c.Motive, maxFileMotive)
		out[c.Tx] = c
	}
	return out, rows.Err()
}
