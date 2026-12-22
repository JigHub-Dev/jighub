package community

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Activity es lo que una cuenta aportó en un día (en UTC).
type Activity struct{ Lands, Issues, Proposals int }

// Total suma las tres clases.
func (a Activity) Total() int { return a.Lands + a.Issues + a.Proposals }

// Contributions cuenta, por día desde since, los cambios que siguen en el tronco, los issues y las propuestas de esas cuentas,
// solo en los proyectos dados (los que quien mira puede ver). La clave es la fecha como 2006-01-02.
func (s *Service) Contributions(ctx context.Context, handles []string, users, projects []uuid.UUID, since time.Time) (map[string]Activity, error) {
	out := map[string]Activity{}
	if len(projects) == 0 || len(handles) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `
		WITH mine AS (`+landsOf+` AND t.landed_at >= $3)
		SELECT to_char(at AT TIME ZONE 'UTC', 'YYYY-MM-DD'), kind, count(*) FROM (
			SELECT landed_at AS at, 'l' AS kind FROM mine WHERE NOT rv
			UNION ALL SELECT created_at, 'i' FROM issues WHERE project_id = ANY($2) AND author_id = ANY($4) AND created_at >= $3
			UNION ALL SELECT created_at, 'p' FROM proposals WHERE project_id = ANY($2) AND author_id = ANY($4) AND created_at >= $3
		) x GROUP BY 1, 2`, handles, projects, since, users)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var day, kind string
		var n int
		if err := rows.Scan(&day, &kind, &n); err != nil {
			return nil, err
		}
		a := out[day]
		switch kind {
		case "l":
			a.Lands = n
		case "i":
			a.Issues = n
		default:
			a.Proposals = n
		}
		out[day] = a
	}
	return out, rows.Err()
}
