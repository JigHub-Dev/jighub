package issues

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// El ritmo de un hito (docs/diseno/HITOS.md): al ritmo de cierre de las últimas semanas, cuándo quedaría sin abiertas. Con
// enjambres que cierran mucho en poco tiempo, mirar solo lo reciente dice más que la media de toda la vida del hito.

const (
	// PaceDays es la ventana que se mira.
	PaceDays = 28
	// maxForecastDays es hasta cuándo se da una fecha; más lejos no dice nada.
	maxForecastDays = 730
)

// Forecast es el día en que quedarían cerradas open issues si se sigue como en los últimos PaceDays, en los que se cerraron
// recent. nil: no hay abiertas, no se cerró nada en la ventana o saldría a más de dos años.
func Forecast(open, recent int, now time.Time) *time.Time {
	if open <= 0 || recent <= 0 {
		return nil
	}
	days := (open*PaceDays + recent - 1) / recent
	if days > maxForecastDays {
		return nil
	}
	y, m, d := now.UTC().Date()
	t := time.Date(y, m, d, 0, 0, 0, 0, time.UTC).AddDate(0, 0, days)
	return &t
}

// paceSince es el primer día (AAAA-MM-DD, UTC) que cuenta para el ritmo.
func paceSince(now time.Time) string {
	return now.UTC().AddDate(0, 0, 1-PaceDays).Format(time.DateOnly)
}

// RecentlyClosed es cuántas issues del hito se cerraron en los últimos PaceDays. Quien llama ya comprobó que lee el proyecto.
func (s *Service) RecentlyClosed(ctx context.Context, projectID, id uuid.UUID, now time.Time) (int, error) {
	rows, err := s.q.MilestoneClosedDays(ctx, store.MilestoneClosedDaysParams{ProjectID: projectID, MilestoneID: &id})
	if err != nil {
		return 0, err
	}
	since, n := paceSince(now), 0
	for _, r := range rows {
		if r.Day >= since {
			n += int(r.N)
		}
	}
	return n, nil
}
