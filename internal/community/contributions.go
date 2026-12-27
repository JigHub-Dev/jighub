package community

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/db"
)

// Activity es lo que una cuenta aportó en un día (en UTC): los cambios que siguen en el tronco, las propuestas unidas, los issues
// que cerró como resueltos y las revisiones que dejó (decisión de comunidad 6: abrir issues o propuestas no suma, ni los
// commits). Reverted son los cambios de ese día que se revirtieron: se enseñan, no suman.
type Activity struct{ Lands, Reverted, Issues, Proposals, Reviews int }

// Total suma lo que cuenta; lo revertido no.
func (a Activity) Total() int { return a.Lands + a.Issues + a.Proposals + a.Reviews }

// Contributions cuenta, por día desde since, lo que aportaron esas cuentas, solo en los proyectos dados (los que quien mira
// puede ver). La clave es la fecha como 2006-01-02. Un issue cerrado por un cambio no se cuenta aparte: ya cuenta el cambio.
func (s *Service) Contributions(ctx context.Context, handles []string, users, projects []uuid.UUID, since time.Time) (map[string]Activity, error) {
	out := map[string]Activity{}
	if len(projects) == 0 || len(handles) == 0 {
		return out, nil
	}
	rows, err := db.Joined{Pool: s.pool}.Query(ctx, `
		WITH mine AS (`+landsOf+` AND t.landed_at >= $3)
		SELECT to_char(at AT TIME ZONE 'UTC', 'YYYY-MM-DD'), kind, count(*) FROM (
			SELECT landed_at AS at, CASE WHEN rv THEN 'x' ELSE 'l' END AS kind FROM mine
			UNION ALL SELECT closed_at, 'i' FROM issues WHERE project_id = ANY($2) AND state = 'closed' AND close_reason = 'resolved'
				AND closed_by_tx IS NULL AND closed_by = ANY($1) AND closed_at >= $3
			UNION ALL SELECT merged_at, 'p' FROM proposals WHERE project_id = ANY($2) AND state = 'merged' AND author_id = ANY($4) AND merged_at >= $3
			UNION ALL SELECT created_at, 'r' FROM land_reviews WHERE project_id = ANY($2) AND reviewer_id = ANY($4) AND created_at >= $3
			UNION ALL SELECT created_at, 'r' FROM proposal_verdicts WHERE project_id = ANY($2) AND reviewer_id = ANY($4) AND created_at >= $3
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
		case "x":
			a.Reverted = n
		case "i":
			a.Issues = n
		case "p":
			a.Proposals = n
		default:
			a.Reviews = n
		}
		out[day] = a
	}
	return out, rows.Err()
}

// MergedProposals cuenta las propuestas unidas de esas cuentas en los proyectos dados: un hecho público del perfil (decisión 8).
func (s *Service) MergedProposals(ctx context.Context, users, projects []uuid.UUID) (int, error) {
	var n int
	if len(users) == 0 || len(projects) == 0 {
		return n, nil
	}
	err := db.Joined{Pool: s.pool}.QueryRow(ctx, `SELECT count(*) FROM proposals WHERE state = 'merged' AND author_id = ANY($1) AND project_id = ANY($2)`, users, projects).Scan(&n)
	return n, err
}
