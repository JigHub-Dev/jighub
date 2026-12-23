package codesearch

import (
	"context"
	"errors"
	"slices"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/obs"
)

// DB es lo que se necesita de PostgreSQL (lo cumple *pgxpool.Pool). Las consultas son a mano y no de sqlc porque la
// preselección de archivos arma su condición según el patrón.
type DB interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Motivos por los que un archivo no se indexa.
const (
	SkipBinary    = "binario"
	SkipMinified  = "minificado"
	SkipLarge     = "grande"
	MaxIndexBytes = 1 << 20 // por encima de 1 MiB no se indexa
	maxLineLen    = 20000   // una línea más larga que esto es código minificado o datos, no algo que se lea
)

// indexed devuelve, de los hashes pedidos, los que ya están en el índice y el motivo de omisión de cada uno ("" si se indexó).
func indexed(ctx context.Context, db DB, project uuid.UUID, hashes []string) (map[string]string, error) {
	out := make(map[string]string, len(hashes))
	if len(hashes) == 0 {
		return out, nil
	}
	rows, err := db.Query(ctx, `SELECT hash, coalesce(skipped, '') FROM code_file WHERE project_id = $1 AND hash = ANY($2::text[])`, project, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var h, skip string
		if err := rows.Scan(&h, &skip); err != nil {
			return nil, err
		}
		out[h] = skip
	}
	return out, rows.Err()
}

// save guarda un archivo (content nil con el motivo, si se omite). Si ya estaba, solo marca que se volvió a ver.
func save(ctx context.Context, db DB, project uuid.UUID, hash string, content *string, size int64, skipped string) error {
	var skip *string
	if skipped != "" {
		skip = &skipped
	}
	_, err := db.Exec(ctx, `INSERT INTO code_file (project_id, hash, content, size, skipped) VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (project_id, hash) DO UPDATE SET last_seen_at = now()`, project, hash, content, size, skip)
	return err
}

// touch marca como vistos los hashes de un árbol, para la limpieza (limpieza.go). Renueva cada 10 minutos, bastante menos que
// SweepGrace: lo que se está usando no vence.
func touch(ctx context.Context, db DB, project uuid.UUID, hashes []string) error {
	if len(hashes) == 0 {
		return nil
	}
	_, err := db.Exec(ctx, `UPDATE code_file SET last_seen_at = now() WHERE project_id = $1 AND hash = ANY($2::text[]) AND last_seen_at < now() - interval '10 minutes'`, project, hashes)
	return err
}

// Con RLS PostgreSQL no puede usar el índice de trigramas (LIKE e ILIKE no son «leakproof») y mira el contenido de todos los
// archivos; en un árbol grande se reparte en varias consultas a la vez, cada una en su conexión y bajo la misma política.
const (
	candidateParts    = 4    // consultas a la vez, como mucho
	candidatePartSize = 1000 // archivos por consulta a partir de los que merece otra
)

// candidates devuelve los hashes (de los dados) cuyo contenido cumple la condición de la preselección. db tiene que admitir
// consultas simultáneas (un pool, no una transacción).
func candidates(ctx context.Context, db DB, project uuid.UUID, hashes []string, need *Need) ([]string, error) {
	if len(hashes) == 0 {
		return nil, nil
	}
	q := `SELECT hash FROM code_file WHERE project_id = $1 AND hash = ANY($2::text[]) AND content IS NOT NULL`
	cond, cargs := need.SQL(3)
	if cond != "" {
		q += " AND " + cond
	}
	parts := min(candidateParts, 1+(len(hashes)-1)/candidatePartSize)
	size := (len(hashes) + parts - 1) / parts
	found := make([][]string, parts)
	errs := make([]error, parts)
	var wg sync.WaitGroup
	for i := range parts {
		chunk := hashes[i*size : min((i+1)*size, len(hashes))]
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer obs.Rescue("codesearch.consulta", &errs[i])
			found[i], errs[i] = queryStrings(ctx, db, q, append([]any{project, chunk}, cargs...)...)
		}()
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return slices.Concat(found...), nil
}

func queryStrings(ctx context.Context, db DB, q string, args ...any) ([]string, error) {
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// contents devuelve el texto de varios archivos por su hash.
func contents(ctx context.Context, db DB, project uuid.UUID, hashes []string) (map[string]string, error) {
	rows, err := db.Query(ctx, `SELECT hash, content FROM code_file WHERE project_id = $1 AND hash = ANY($2::text[]) AND content IS NOT NULL`, project, hashes)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string, len(hashes))
	for rows.Next() {
		var h, c string
		if err := rows.Scan(&h, &c); err != nil {
			return nil, err
		}
		out[h] = c
	}
	return out, rows.Err()
}

// noneCanMatch dice, preguntando solo al índice, que en el proyecto no puede haber coincidencias: ningún contenido guardado
// cumple la condición de la búsqueda y el índice tiene todo el texto de la punta. Lo segundo solo se sabe lejos del tope: un
// archivo queda fuera cuando no cabe, y ninguno pasa de MaxIndexBytes. En la duda (sin condición, cerca del tope, sin texto) es
// falso y se busca como siempre.
func noneCanMatch(ctx context.Context, db DB, project uuid.UUID, need *Need) (bool, error) {
	cond, args := need.SQL(3)
	if cond == "" {
		return false, nil
	}
	var none bool
	err := db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM code_index_state WHERE project_id = $1 AND text_bytes > 0 AND text_bytes < $2)
		AND NOT EXISTS (SELECT 1 FROM code_file WHERE project_id = $1 AND content IS NOT NULL AND `+cond+`)`,
		append([]any{project, MaxProjectBytes() - MaxIndexBytes}, args...)...).Scan(&none)
	return none, err
}

// State es hasta dónde dejó indexado el trabajo del tronco.
type State struct {
	Tx      uint64
	Files   int
	Omitted int
}

// StateOf lee el estado del índice de un proyecto (cero si nunca se indexó).
func StateOf(ctx context.Context, db DB, project uuid.UUID) (State, error) {
	var tx int64
	var st State
	err := db.QueryRow(ctx, `SELECT tx, files, omitted FROM code_index_state WHERE project_id = $1`, project).Scan(&tx, &st.Files, &st.Omitted)
	if errors.Is(err, pgx.ErrNoRows) {
		return State{}, nil
	}
	st.Tx = uint64(tx)
	return st, err
}

// SetState guarda hasta qué @N está indexado el tronco.
func SetState(ctx context.Context, db DB, project uuid.UUID, st State) error {
	_, err := db.Exec(ctx, `INSERT INTO code_index_state (project_id, tx, files, omitted) VALUES ($1, $2, $3, $4)
		ON CONFLICT (project_id) DO UPDATE SET tx = EXCLUDED.tx, files = EXCLUDED.files, omitted = EXCLUDED.omitted, updated_at = now()`,
		project, int64(st.Tx), st.Files, st.Omitted)
	return err
}
