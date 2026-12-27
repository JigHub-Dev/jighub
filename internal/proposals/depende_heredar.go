package proposals

// Repartir no suelta lo que frena por «depende de #N» (depende.go): las partes esperan lo mismo que la original, y quien
// esperaba a la original espera también a las partes. Cada dependencia conserva quién la puso (depends_free, depends_agent_by),
// que es lo que mira removalStop.

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
	"jighub/internal/textos"
)

// lockDependencies es el candado del proyecto con el que se añaden dependencias: sin él, dos a la vez cierran un círculo.
func lockDependencies(ctx context.Context, tx pgx.Tx, project uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('propuesta-depende:' || $1::text, 0))`, project.String())
	return err
}

const (
	inheritOwnQuery = `UPDATE proposals n SET depends_on = o.depends_on, depends_free = o.depends_free, depends_agent_by = o.depends_agent_by
FROM proposals o WHERE o.id = $1 AND n.id = ANY($2::uuid[])`
	// Una que esperaba a la #$2 y a la que no le caben las $3 de más (el tope es $4).
	noRoomForPartsQuery = `SELECT number FROM proposals WHERE project_id = $1 AND $2::int = ANY(depends_on) AND state <> 'merged'
AND cardinality(depends_on) + $3::int > $4::int ORDER BY number LIMIT 1`
	// Las que esperaban a la #$2 esperan además a las $3. Si la #$2 se cierra ($4), las partes ocupan su sitio.
	inheritFromOriginalQuery = `UPDATE proposals SET
depends_on = (CASE WHEN $4::boolean THEN array_remove(depends_on, $2::int) ELSE depends_on END) || $3::int[],
depends_free = (CASE WHEN $4::boolean THEN array_remove(depends_free, $2::int) ELSE depends_free END)
	|| (CASE WHEN $2::int = ANY(depends_free) THEN $3::int[] ELSE '{}'::int[] END),
depends_agent_by = (CASE WHEN $4::boolean THEN depends_agent_by - $2::int::text ELSE depends_agent_by END)
	|| COALESCE((SELECT jsonb_object_agg(n, depends_agent_by->($2::int::text)) FROM unnest($3::int[]) AS n
		WHERE depends_agent_by ? ($2::int::text)), '{}'::jsonb),
updated_at = now()
WHERE project_id = $1 AND $2::int = ANY(depends_on) AND state <> 'merged'
RETURNING id, number, state`
	// Las cerradas que iban encima de la #$2 (sin depender de ella por otra vía): al repartirla no estorban, pero reabiertas
	// entrarían sin lo que se fue a las partes $3. El tope es $4.
	noRoomForStackedQuery = `SELECT number FROM proposals WHERE project_id = $1 AND below_number = $2::int AND state = 'closed'
AND NOT ($2::int = ANY(depends_on)) AND cardinality(depends_on) + $3::int > $4::int ORDER BY number LIMIT 1`
	inheritStackedQuery = `UPDATE proposals SET
depends_on = depends_on || ARRAY(SELECT n FROM unnest($3::int[]) AS n WHERE NOT n = ANY(depends_on)), updated_at = now()
WHERE project_id = $1 AND below_number = $2::int AND state = 'closed' AND NOT ($2::int = ANY(depends_on))
RETURNING id, number, state`
)

// heir es una que esperaba a la repartida y ahora espera también a sus partes.
type heir struct {
	id     uuid.UUID
	number int
	open   bool
}

// inheritDependencies va en la transacción de Split, con lockDependencies tomado. parts son las nuevas; closing, que la
// original (número number) se cierra.
func inheritDependencies(ctx context.Context, tx pgx.Tx, project, original uuid.UUID, number int, parts []store.Proposal, closing bool) ([]heir, error) {
	ids, numbers := make([]uuid.UUID, len(parts)), make([]int32, len(parts))
	for i, x := range parts {
		ids[i], numbers[i] = x.ID, x.Number
	}
	if _, err := tx.Exec(ctx, inheritOwnQuery, original, ids); err != nil {
		return nil, err
	}
	more := len(parts)
	if closing {
		more--
	}
	var full int32
	err := tx.QueryRow(ctx, noRoomForPartsQuery, project, number, more, MaxDependencies).Scan(&full)
	switch {
	case err == nil:
		return nil, decir(func(c context.Context) string {
			return textos.RevisionCompararPropRepartoDepende.T(c, full, number) + " " + textos.RevisionCompararPropRepartoNoCaben.T(c, more, MaxDependencies)
		})
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	err = tx.QueryRow(ctx, noRoomForStackedQuery, project, number, len(parts), MaxDependencies).Scan(&full)
	switch {
	case err == nil:
		return nil, decir(func(c context.Context) string {
			return textos.RevisionCompararPropRepartoEncima.T(c, full, number) + " " + textos.RevisionCompararPropRepartoNoCaben.T(c, len(parts), MaxDependencies)
		})
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, err
	}
	// Antes las cerradas de encima: las que dependen de la original son otras y van después.
	out, err := collectHeirs(ctx, tx, inheritStackedQuery, project, number, numbers)
	if err != nil {
		return nil, err
	}
	waiting, err := collectHeirs(ctx, tx, inheritFromOriginalQuery, project, number, numbers, closing)
	if err != nil {
		return nil, err
	}
	return append(out, waiting...), nil
}

func collectHeirs(ctx context.Context, tx pgx.Tx, query string, args ...any) ([]heir, error) {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []heir
	for rows.Next() {
		var h heir
		var n int32
		var state string
		if err := rows.Scan(&h.id, &n, &state); err != nil {
			return nil, err
		}
		h.number, h.open = int(n), state == StateOpen
		out = append(out, h)
	}
	return out, rows.Err()
}

// tellHeirs deja dicho en cada una que ahora espera a las partes, y retira la unión que tuviera pedida.
func (s *Service) tellHeirs(ctx context.Context, p store.Project, by store.User, heirs []heir, parts []int) {
	for _, h := range heirs {
		for _, on := range parts {
			_ = s.conv.RecordEvent(ctx, Subject(s.cp(ctx, p), h.number), convActor(by), eventDependsOn, map[string]any{"on": on})
		}
		if h.open {
			s.autoOff(ctx, p, h.id, fmt.Sprintf("ahora depende de %s", numberList(parts)), &by.ID) // idioma: no (se guarda con el evento)
		}
		s.changed(p, h.number)
	}
}
