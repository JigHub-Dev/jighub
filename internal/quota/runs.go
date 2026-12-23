package quota

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Month es el mes natural (UTC) en el que cae now: lo que se cuenta y se factura va por meses.
func Month(now time.Time) pgtype.Date {
	y, m, _ := now.UTC().Date()
	return pgtype.Date{Time: time.Date(y, m, 1, 0, 0, 0, 0, time.UTC), Valid: true}
}

// CountRun anota una ejecución más de la organización en el mes y comprueba la cuota. Va dentro de la transacción que la
// crea (q): si no cabe devuelve *Exceeded y quien llama deshace la transacción, con lo anotado. Se anota también en la
// instalación propia, donde nada se limita, para el informe de uso. Con s nil no hace nada.
func (s *Service) CountRun(ctx context.Context, q store.Querier, org uuid.UUID, now time.Time) error {
	if s == nil {
		return nil
	}
	n, err := q.AddOrgMonthRun(ctx, store.AddOrgMonthRunParams{OrgID: org, Month: Month(now)})
	if err != nil || !s.Enforce {
		return err
	}
	l, err := s.Limits(ctx, q, org)
	if err != nil {
		return err
	}
	if lim := l.Limit[RunsPerMonth]; lim != nil && int(n) > *lim {
		return s.exceeded(ctx, q, org, l, RunsPerMonth, int(n)-1, 1)
	}
	return nil
}
