package deployments

// Un despliegue que se queda «en curso» (el guion murió, nadie lo cerró) se da por fallido pasado el límite del entorno: si no,
// en uno de «uno a la vez» nada más volvería a empezar.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// MaxRunMinutes es el límite más largo que admite un entorno: 7 días.
const MaxRunMinutes = 7 * 24 * 60

// TimeOut cierra como fallidos los que pasaron el límite.
func (s *Service) TimeOut(ctx context.Context) error {
	all := rls.Maintenance(ctx, "dar por fallidos los despliegues que pasaron el límite de su entorno, de cualquier organización")
	rows, err := s.q.ListRunningDeployments(all)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range rows {
		if err := s.timeOut(all, r); err != nil {
			failed = append(failed, fmt.Errorf("despliegue %s: %w", r.ID, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) timeOut(ctx context.Context, r store.Deployment) error {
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
	if env.Removed || env.RunTimeoutMinutes == 0 || !r.StartedAt.Valid || r.StartedAt.Time.Add(time.Duration(env.RunTimeoutMinutes)*time.Minute).After(s.now()) {
		return nil
	}
	note := fmt.Sprintf("Se dio por fallido: llevaba más de %d minutos en curso sin que nadie dijera cómo acabó.", env.RunTimeoutMinutes)
	d, err := s.move(ctx, p, system, env, store.AdvanceDeploymentParams{State: StateFailed, OutcomeNote: note, ProjectID: p.ID, ID: r.ID,
		FromStates: []string{StateRunning}}, "", note, nil)
	var e *Error
	if errors.As(err, &e) && e.Kind == KindConflict {
		return nil // se cerró entretanto
	} else if err != nil {
		return err
	}
	s.emit(ctx, p, d, ActionStatus, system)
	s.rollbackFailed(ctx, p, env, d)
	return nil
}
