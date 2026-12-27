package aparatos

// Lo último de cada agente: su último cambio, lo que entró y le revirtieron en el último día y los tokens de modelo que ha
// gastado hoy. Para mirar de un vistazo muchos agentes por la mañana (la lista de la web, la API, jh y MCP).

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

const (
	recentWindow  = 7 * 24 * time.Hour // hasta dónde se busca el último cambio
	recentChanges = 5000               // cambios de la ventana que se miran, los más nuevos
	recentReverts = 500                // reversiones del último día que se miran
)

// RecentWork es lo último de un agente. Lo del último cambio es de los últimos 7 días; LastAt cero: ninguno.
type RecentWork struct {
	LastTx      int64
	LastAt      time.Time
	LastProject uuid.UUID
	Changes     int // entrados en las últimas 24 horas
	Reverted    int // suyos revertidos en las últimas 24 horas
	Tokens      int64
}

// Recent lee lo último de esos agentes. No decide nada: los ids vienen ya autorizados, seen son los proyectos que quien
// mira ve y member aquellos de los que es miembro (el gasto es de miembros).
func (s *Service) Recent(ctx context.Context, ids, seen, member []uuid.UUID, now time.Time) (map[uuid.UUID]RecentWork, error) {
	out := map[uuid.UUID]RecentWork{}
	if len(ids) == 0 {
		return out, nil
	}
	ctx = rls.Maintenance(ctx, "lo último de tus agentes: cruza organizaciones; solo los proyectos que quien mira ve") // idioma: no
	day := now.Add(-24 * time.Hour)
	var agent, project uuid.UUID
	var tx int64
	var at time.Time
	if len(seen) > 0 {
		rows, err := s.pool.Query(ctx, `SELECT a.author_id, t.project_id, t.tx, t.landed_at FROM (
				SELECT project_id, tx, landed_at FROM trunk_index WHERE project_id = ANY($1) AND landed_at >= $2 AND kind = 'land'
				ORDER BY landed_at DESC LIMIT $4) t
			JOIN change_authors a ON a.project_id = t.project_id AND a.tx = t.tx
			WHERE a.author_id = ANY($3)`, seen, now.Add(-recentWindow), ids, recentChanges)
		if err != nil {
			return nil, err
		}
		if _, err := pgx.ForEachRow(rows, []any{&agent, &project, &tx, &at}, func() error {
			x := out[agent]
			if at.After(x.LastAt) {
				x.LastAt, x.LastTx, x.LastProject = at, tx, project
			}
			if at.After(day) {
				x.Changes++
			}
			out[agent] = x
			return nil
		}); err != nil {
			return nil, err
		}
		rows, err = s.pool.Query(ctx, `SELECT a.author_id, count(*)::int FROM (
				SELECT project_id, of_tx FROM trunk_index WHERE project_id = ANY($1) AND landed_at >= $2 AND kind = 'revert' AND of_tx IS NOT NULL
				ORDER BY landed_at DESC LIMIT $4) r
			JOIN change_authors a ON a.project_id = r.project_id AND a.tx = r.of_tx
			WHERE a.author_id = ANY($3) GROUP BY a.author_id`, seen, day, ids, recentReverts)
		if err != nil {
			return nil, err
		}
		var n int
		if _, err := pgx.ForEachRow(rows, []any{&agent, &n}, func() error {
			x := out[agent]
			x.Reverted = n
			out[agent] = x
			return nil
		}); err != nil {
			return nil, err
		}
	}
	if len(member) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT account_id, sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens)::bigint
		FROM agent_token_usage WHERE account_id = ANY($1) AND project_id = ANY($2) AND day >= $3::date GROUP BY account_id`,
		ids, member, now.UTC().Format(time.DateOnly))
	if err != nil {
		return nil, err
	}
	var used int64
	_, err = pgx.ForEachRow(rows, []any{&agent, &used}, func() error {
		x := out[agent]
		x.Tokens = used
		out[agent] = x
		return nil
	})
	return out, err
}
