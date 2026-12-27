package community

// Cuánto lleva una cuenta de los cupos de comunidad («jh topes»): los mismos registros que miran el alta de una discusión y la
// de un reporte.

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/tope"
)

// Usage son las discusiones y los reportes de u en las últimas 24 horas frente al cupo de su reputación. El de discusiones no
// se aplica en los proyectos que u mantiene.
func (s *Service) Usage(ctx context.Context, u store.User) ([]tope.Consumo, error) {
	q, _, err := s.QuotasOf(ctx, u)
	if err != nil {
		return nil, err
	}
	budget, err := s.discussionBudget(ctx, u, uuid.Nil) // un agente de organización ve el cupo compartido
	if err != nil {
		return nil, err
	}
	opened, err := budget.opened(ctx, s.q)
	if err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT created_at FROM reports WHERE reporter_id = $1 AND created_at > $2`, u.ID, since24h())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var reports []time.Time
	for rows.Next() {
		var at time.Time
		if err := rows.Scan(&at); err != nil {
			return nil, err
		}
		reports = append(reports, at)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := time.Now()
	return []tope.Consumo{
		tope.Windowed("discussions_reputation_day", "Discusiones nuevas en 24 horas en proyectos que no mantienes", q.DiscussionsPerDay, opened, 24*time.Hour, now), // idioma: no
		tope.Windowed("reports_day", "Reportes en 24 horas", q.ReportsPerDay, reports, 24*time.Hour, now),                                                           // idioma: no
	}, nil
}
