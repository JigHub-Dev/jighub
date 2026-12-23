package community

// La actividad de una cuenta por semanas y lo que le verificaron en cada proyecto. Solo cuenta los proyectos que se le pasan:
// los que quien mira puede ver.

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// activityWeeks son las semanas de un año tal como las pinta el calendario del perfil.
const activityWeeks = 53

// ActivityWeek es la actividad de una semana, de lunes a domingo (UTC).
type ActivityWeek struct {
	Monday time.Time
	Activity
}

// ActivityWeeks agrupa por semanas los días de Contributions: las 53 que terminan en la de now, la más antigua primero.
func ActivityWeeks(days map[string]Activity, now time.Time) []ActivityWeek {
	now = now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	start := today.AddDate(0, 0, -int((today.Weekday()+6)%7)-7*(activityWeeks-1))
	out := make([]ActivityWeek, activityWeeks)
	for i := range out {
		out[i].Monday = start.AddDate(0, 0, 7*i)
	}
	i := 0
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		a, w := days[d.Format(time.DateOnly)], &out[i/7]
		w.Lands += a.Lands
		w.Reverted += a.Reverted
		w.Issues += a.Issues
		w.Proposals += a.Proposals
		w.Reviews += a.Reviews
		i++
	}
	return out
}

// ProjectWork es lo de unas cuentas en un proyecto: sus cambios, cuántos siguen y, de los que siguen, cuántos quedaron cubiertos
// por una corrida en verde del verificador y cuántos aprobó una persona.
type ProjectWork struct {
	ProjectID                              uuid.UUID
	Lands, Kept, Reverted, Green, Reviewed int
	Last                                   time.Time
}

// WorkByProject lista los proyectos donde esas cuentas tienen cambios, lo último tocado primero.
func (s *Service) WorkByProject(ctx context.Context, handles []string, projects []uuid.UUID, limit int) ([]ProjectWork, error) {
	if len(projects) == 0 || len(handles) == 0 {
		return nil, nil
	}
	rows, err := s.pool.Query(ctx, `
		WITH g AS (SELECT project_id, max(tip) AS gt FROM verify_runs WHERE ok AND project_id = ANY($2) GROUP BY project_id),
		mine AS (`+landsOf+`)
		SELECT m.project_id, count(*), count(*) FILTER (WHERE NOT m.rv), count(*) FILTER (WHERE m.rv),
		       count(*) FILTER (WHERE NOT m.rv AND m.tx <= coalesce(g.gt, 0)),
		       count(*) FILTER (WHERE NOT m.rv AND EXISTS (SELECT 1 FROM land_reviews r
		           WHERE r.project_id = m.project_id AND r.tx = m.tx AND r.state = 'ok' AND r.reviewer_kind <> 'agent' AND r.withdrawn_at IS NULL)),
		       max(m.landed_at)
		FROM mine m LEFT JOIN g ON g.project_id = m.project_id
		GROUP BY m.project_id ORDER BY max(m.landed_at) DESC LIMIT $3`, handles, projects, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProjectWork
	for rows.Next() {
		var p ProjectWork
		if err := rows.Scan(&p.ProjectID, &p.Lands, &p.Kept, &p.Reverted, &p.Green, &p.Reviewed, &p.Last); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
