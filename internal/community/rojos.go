package community

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// La regla única de rojo o verde, la de Verificación: una corrida que falló sigue valiendo mientras el @verde de jig no cubra
// su @N. @verde puede avanzar sin una corrida nueva (tras revertir queda un árbol ya probado). Está dos veces seguidas porque
// unos la preguntan en Go y otros dentro de una consulta: se cambian juntas.

// RedStands dice si esa corrida sigue en rojo. green es el @verde; 0 si no hay ninguno.
func RedStands(ok bool, tip, green uint64) bool { return !ok && tip > green }

// redStandsSQL es RedStands sobre la corrida v (verify_runs) y lo último que se leyó de jig, n (project_now, que puede faltar).
const redStandsSQL = `(NOT v.ok AND v.tip > coalesce(n.green, 0))`

// RedRun es un proyecto en rojo: su última corrida observada del verificador falló y @verde no la ha dejado atrás.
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
		SELECT p.id, f.since, v.run_ms + v.duration_ms, v.tip, g.run_ms + g.duration_ms, g.tip
		FROM unnest($1::uuid[]) AS p(id)
		LEFT JOIN project_now n ON n.project_id = p.id
		CROSS JOIN LATERAL (SELECT ok, tip, run_ms, duration_ms FROM verify_runs WHERE project_id = p.id ORDER BY run_ms DESC LIMIT 1) v
		LEFT JOIN LATERAL (SELECT tip, run_ms, duration_ms FROM verify_runs WHERE project_id = p.id AND ok ORDER BY run_ms DESC LIMIT 1) g ON true
		LEFT JOIN LATERAL (SELECT v.run_ms + v.duration_ms AS since FROM verify_runs v
			WHERE v.project_id = p.id AND `+redStandsSQL+` AND v.run_ms > coalesce(g.run_ms, -1) ORDER BY v.run_ms LIMIT 1) f ON true
		WHERE `+redStandsSQL+`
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
