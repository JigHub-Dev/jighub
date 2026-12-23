package community

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// RedRun es un proyecto cuya última corrida observada del verificador falló.
type RedRun struct {
	Project uuid.UUID
	Since   time.Time // cuándo terminó la primera corrida roja que sigue al último verde
	At      time.Time // cuándo terminó la última corrida
	Tip     int64     // @N que cubrió la última corrida
	HasOK   bool      // alguna vez hubo verde (OKTip y OKAt valen)
	OKTip   int64
	OKAt    time.Time
}

// RedRuns dice cuáles de esos proyectos están en rojo, en una sola consulta, el que lleva más tiempo primero. Qué proyectos
// entran lo decide quien llama con authz: aquí no se mira ningún permiso. Uno sin corridas no está en rojo.
func (s *Service) RedRuns(ctx context.Context, projects []uuid.UUID) ([]RedRun, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		SELECT p.id, f.since, l.run_ms + l.duration_ms, l.tip, g.run_ms + g.duration_ms, g.tip
		FROM unnest($1::uuid[]) AS p(id)
		CROSS JOIN LATERAL (SELECT ok, tip, run_ms, duration_ms FROM verify_runs WHERE project_id = p.id ORDER BY run_ms DESC LIMIT 1) l
		LEFT JOIN LATERAL (SELECT tip, run_ms, duration_ms FROM verify_runs WHERE project_id = p.id AND ok ORDER BY run_ms DESC LIMIT 1) g ON true
		LEFT JOIN LATERAL (SELECT run_ms + duration_ms AS since FROM verify_runs
			WHERE project_id = p.id AND NOT ok AND run_ms > coalesce(g.run_ms, -1) ORDER BY run_ms LIMIT 1) f ON true
		WHERE NOT l.ok
		ORDER BY f.since, p.id`, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RedRun
	for rows.Next() {
		var r RedRun
		var since, at int64
		var okAt, okTip *int64
		if err := rows.Scan(&r.Project, &since, &at, &r.Tip, &okAt, &okTip); err != nil {
			return nil, err
		}
		r.Since, r.At = time.UnixMilli(since).UTC(), time.UnixMilli(at).UTC()
		if okAt != nil && okTip != nil {
			r.HasOK, r.OKAt, r.OKTip = true, time.UnixMilli(*okAt).UTC(), *okTip
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// TrunkTips es la punta indexada del tronco principal de cada uno de esos proyectos, en una sola consulta; el que no tiene
// índice no sale. Como RedRuns, no mira permisos.
func (s *Service) TrunkTips(ctx context.Context, projects []uuid.UUID) (map[uuid.UUID]uint64, error) {
	rows, err := s.pool.Query(ctx, `SELECT project_id, indexed_tip FROM trunk_index_state WHERE project_id = ANY($1::uuid[])`, projects)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]uint64{}
	for rows.Next() {
		var id uuid.UUID
		var tip int64
		if err := rows.Scan(&id, &tip); err != nil {
			return nil, err
		}
		out[id] = uint64(tip)
	}
	return out, rows.Err()
}
