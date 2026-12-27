package codesearch

// Qué se queda en el índice. Guarda la punta del tronco; lo que deja de estar en ella, y lo que alguien pidió mirar en un @N
// antiguo, dura SweepGrace desde que salió o se pidió (`off_tip_at`: solo lo llevan esas filas, así un cambio de la punta no
// reescribe las demás), cada proyecto tiene un tope de texto y la instalación otro, pasado el cual no entran proyectos
// nuevos. Todo lo que se borra se rehace desde jigd al pedirlo.
//
// La limpieza corre con el trabajo de la punta. Primero marca lo que salió y desmarca lo que volvió; después borra por tandas lo
// que venció. Cortada en cualquier punto no pierde nada: una fila sin marca no vence. `swept_tx` solo la escribe ella, así que
// otra instancia no puede darla por hecha.

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/rls"
)

const (
	// DefaultMaxProjectBytes es el texto que guarda el índice de cada proyecto si no se configura (JIGHUB_SEARCH_INDEX_MB).
	DefaultMaxProjectBytes = 256 << 20
	// SweepGrace es cuánto dura un contenido que no está en la punta desde que salió de ella o se pidió.
	SweepGrace = time.Hour
	// Una pasada borra como mucho sweepBatches tandas de sweepBatch filas, cada una en su transacción; lo demás queda para la
	// siguiente.
	sweepBatch   = 200
	sweepBatches = 20
)

var maxProjectBytes atomic.Int64

// SetMaxProjectBytes fija el tope de texto indexado por proyecto. Se llama al arrancar.
func SetMaxProjectBytes(n int64) { maxProjectBytes.Store(n) }

// MaxProjectBytes es el tope de texto indexado por proyecto.
func MaxProjectBytes() int64 {
	if n := maxProjectBytes.Load(); n > 0 {
		return n
	}
	return DefaultMaxProjectBytes
}

func (ix *Indexer) limit() int64 {
	if ix.MaxBytes > 0 {
		return ix.MaxBytes
	}
	return MaxProjectBytes()
}

var maxTotalBytes atomic.Int64

// SetMaxTotalBytes fija el texto de todos los proyectos a partir del cual no se indexan proyectos nuevos (0: sin tope). Se llama
// al arrancar.
func SetMaxTotalBytes(n int64) { maxTotalBytes.Store(n) }

func (ix *Indexer) totalLimit() int64 {
	if ix.MaxTotal > 0 {
		return ix.MaxTotal
	}
	return maxTotalBytes.Load()
}

// totalBytes es el texto que guarda la instalación, según lo apuntado por proyecto: no recorre code_file.
func totalBytes(ctx context.Context, db DB) (n int64, err error) {
	ctx = rls.Maintenance(ctx, "índice de búsqueda: el tope de la instalación suma lo apuntado de los proyectos de todas las organizaciones") // idioma: no
	err = db.QueryRow(ctx, `SELECT coalesce(sum(text_bytes), 0)::bigint FROM code_index_state`).Scan(&n)
	return n, err
}

// count apunta cuánto texto guarda el proyecto, también si quien indexaba ya se fue.
func (ix *Indexer) count(ctx context.Context, project uuid.UUID) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_, err := ix.DB.Exec(ctx, `INSERT INTO code_index_state (project_id, tx, text_bytes)
		SELECT $1::uuid, 0, coalesce(sum(size), 0) FROM code_file WHERE project_id = $1::uuid AND content IS NOT NULL
		ON CONFLICT (project_id) DO UPDATE SET text_bytes = EXCLUDED.text_bytes`, project)
	return err
}

// textBytes es el texto que el índice guarda de un proyecto.
func textBytes(ctx context.Context, db DB, project uuid.UUID) (n int64, err error) {
	err = db.QueryRow(ctx, `SELECT coalesce(sum(size), 0)::bigint FROM code_file WHERE project_id = $1 AND content IS NOT NULL`, project).Scan(&n)
	return n, err
}

// markOffTip pone la marca a lo que no está en keep y la quita de lo que sí; solo escribe las filas que cambian de lado. Con
// keep vacío o nulo no queda nada dentro.
const markOffTip = `UPDATE code_file c SET off_tip_at = CASE WHEN c.off_tip_at IS NULL THEN now() END
	FROM (
		SELECT f.hash, k.h IS NOT NULL AS kept
		FROM code_file f LEFT JOIN unnest($2::text[]) AS k(h) ON k.h = f.hash
		WHERE f.project_id = $1
	) t
	WHERE c.project_id = $1 AND c.hash = t.hash AND t.kept = (c.off_tip_at IS NOT NULL)`

// pruneDue dice, sin mandar otra vez la lista, si deleteBatch tiene algo que borrar.
const pruneDue = `SELECT EXISTS (SELECT 1 FROM code_file WHERE project_id = $1 AND off_tip_at < $2::timestamptz)
	OR (SELECT coalesce(sum(size), 0) FROM code_file WHERE project_id = $1 AND content IS NOT NULL) > $3::bigint`

// deleteBatch borra hasta sweepBatch filas del proyecto: las que no están en keep y tienen la marca desde antes de cutoff, y el
// texto que pasa del tope (primero lo que no está en keep y después lo más grande, el mismo orden con que Ensure lo deja fuera).
const deleteBatch = `DELETE FROM code_file WHERE project_id = $1 AND hash IN (
	SELECT hash FROM (
		SELECT c.hash, c.off_tip_at, c.content IS NOT NULL AS has_text, k.h IS NOT NULL AS kept,
			sum(CASE WHEN c.content IS NULL THEN 0 ELSE c.size END) OVER (ORDER BY (k.h IS NOT NULL) DESC, c.size, c.hash) AS upto
		FROM code_file c LEFT JOIN unnest($2::text[]) AS k(h) ON k.h = c.hash
		WHERE c.project_id = $1
	) f
	WHERE (NOT kept AND off_tip_at < $3::timestamptz) OR (has_text AND upto > $4::bigint)
	LIMIT $5)`

// prune borra por tandas; done dice que no quedó nada por borrar. keep son los hashes del árbol que se quiere conservar.
func (ix *Indexer) prune(ctx context.Context, project uuid.UUID, keep []string, cutoff time.Time) (deleted int64, done bool, err error) {
	if _, err := ix.DB.Exec(ctx, markOffTip, project, keep); err != nil {
		return 0, false, err
	}
	var due bool
	if err := ix.DB.QueryRow(ctx, pruneDue, project, cutoff, ix.limit()).Scan(&due); err != nil || !due {
		return 0, err == nil, err
	}
	for range sweepBatches {
		tag, err := ix.DB.Exec(ctx, deleteBatch, project, keep, cutoff, ix.limit(), sweepBatch)
		if err != nil {
			return deleted, false, err
		}
		deleted += tag.RowsAffected()
		if tag.RowsAffected() < sweepBatch {
			return deleted, true, nil
		}
	}
	return deleted, false, nil
}

// SweepDue dice si el índice del proyecto puede guardar algo de más con la punta en tip: no se limpió para esa punta, hay filas
// fuera de ella que ya pasaron su plazo, o el texto pasa del tope.
func (ix *Indexer) SweepDue(ctx context.Context, project uuid.UUID, tip uint64) (due bool, err error) {
	err = ix.DB.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM code_index_state WHERE project_id = $1 AND swept_tx = $2)
		OR EXISTS (SELECT 1 FROM code_file WHERE project_id = $1 AND off_tip_at < now() - make_interval(secs => $3))
		OR (SELECT coalesce(sum(size), 0) FROM code_file WHERE project_id = $1 AND content IS NOT NULL) > $4::bigint`,
		project, int64(tip), SweepGrace.Seconds(), ix.limit()).Scan(&due)
	return due, err
}

// Sweep limpia el índice de un proyecto cuya punta es tip. Borra como mucho una pasada; cuando no queda nada lo apunta, y hasta
// entonces SweepDue sigue diciendo que toca.
func (ix *Indexer) Sweep(ctx context.Context, project uuid.UUID, tip *Snapshot) (int64, error) {
	var cutoff time.Time
	if err := ix.DB.QueryRow(ctx, `SELECT now() - make_interval(secs => $1)`, SweepGrace.Seconds()).Scan(&cutoff); err != nil {
		return 0, err
	}
	deleted, done, err := ix.prune(ctx, project, tip.Hashes(), cutoff)
	if cerr := ix.count(ctx, project); err == nil {
		err = cerr
	}
	if err != nil || !done {
		return deleted, err
	}
	_, err = ix.DB.Exec(ctx, `INSERT INTO code_index_state (project_id, tx, swept_tx) VALUES ($1, 0, $2)
		ON CONFLICT (project_id) DO UPDATE SET swept_tx = EXCLUDED.swept_tx`, project, int64(tip.Tx))
	return deleted, err
}
