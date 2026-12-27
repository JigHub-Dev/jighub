package deployments

// Lo que pasa con un pedido que nadie decide: se recuerda a quien puede decidirlo y, si el entorno lo dice, caduca.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// RemindEvery es cada cuánto se recuerda un pedido sin decidir.
const RemindEvery = 24 * time.Hour

// system es quien firma lo que jighub hace solo: sin cuenta.
var system = Who{Actor: authz.Actor{Handle: "jighub"}}

// Tick es la pasada periódica: pide lo que los entornos piden solos, suelta lo que ya puede empezar, caduca lo que nadie decidió a tiempo y recuerda lo que sigue
// esperando.
func (s *Service) Tick(ctx context.Context) error {
	return errors.Join(s.TimeOut(ctx), s.AutoRollbacks(ctx), s.AutoRequests(ctx), s.Release(ctx), s.Pending(ctx))
}

// Pending mira los pedidos sin decidir.
func (s *Service) Pending(ctx context.Context) error {
	all := rls.Maintenance(ctx, "caducar y recordar los pedidos de despliegue sin decidir, de cualquier organización") // idioma: no (rls)
	rows, err := s.q.ListRequestedDeployments(all)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range rows {
		if err := s.pending(all, r); err != nil {
			failed = append(failed, fmt.Errorf("despliegue %s: %w", r.ID, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) pending(ctx context.Context, r store.Deployment) error {
	p, err := s.q.GetProjectByID(ctx, r.ProjectID)
	if err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	envs, err := s.envsByID(ctx, p)
	if err != nil {
		return err
	}
	env := envs[r.EnvironmentID]
	if env.Removed {
		return nil
	}
	now := s.now()
	if env.ExpireHours > 0 && !r.CreatedAt.Time.Add(time.Duration(env.ExpireHours)*time.Hour).After(now) {
		note := textos.EntregaCNotaCaduco.T(textos.EntregaAES(), env.ExpireHours)
		d, err := s.move(ctx, p, system, env, store.AdvanceDeploymentParams{State: StateCancelled, OutcomeNote: note, ProjectID: p.ID, ID: r.ID,
			FromStates: []string{StateRequested}}, DecisionExpire, note, nil)
		var e *Error
		if errors.As(err, &e) && e.Kind == KindConflict {
			return nil // alguien lo decidió entretanto
		} else if err != nil {
			return err
		}
		s.emit(ctx, p, d, ActionStatus, system)
		return nil
	}
	n, err := s.q.MarkDeploymentReminded(ctx, store.MarkDeploymentRemindedParams{At: pgtype.Timestamptz{Time: now, Valid: true}, ProjectID: p.ID, ID: r.ID,
		Before: pgtype.Timestamptz{Time: now.Add(-RemindEvery), Valid: true}})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && n == 0 {
		return nil
	} else if err != nil {
		return err
	}
	s.emit(ctx, p, deploymentOf(r, env), ActionReminder, system)
	return nil
}
