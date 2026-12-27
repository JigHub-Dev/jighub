package community

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/rls"
)

// AnnounceExpiredLimits cuenta fuera (OnLimit) los límites de interacción de proyecto que vencieron solos, igual que si
// alguien los hubiera quitado. Cada uno se avisa una vez; dice cuántos avisó. Lo llama la tarea de lo que caduca.
func (s *Service) AnnounceExpiredLimits(ctx context.Context, limit int32) (int, error) {
	if s.OnLimit == nil {
		return 0, nil
	}
	all := rls.Maintenance(ctx, "avisar de los límites de interacción vencidos de todas las organizaciones") // idioma: no
	rows, err := s.q.ClaimExpiredInteractionLimits(all, limit)
	if err != nil {
		return 0, err
	}
	n := 0
	var failed []error
	for _, r := range rows {
		if r.Superseded {
			continue
		}
		p, err := s.q.GetProjectByID(all, r.ProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			failed = append(failed, err, s.q.UnclaimExpiredInteractionLimit(context.WithoutCancel(all), r.ID))
			continue
		}
		s.OnLimit(rls.WithOrg(ctx, p.OrgID), p, "", time.Time{})
		n++
	}
	return n, errors.Join(failed...)
}

// AnnounceExpiredOrgLimits hace lo mismo con los de toda una organización, en cada proyecto al que alcanzaban (OnOrgLimit).
// Dice cuántos límites avisó.
func (s *Service) AnnounceExpiredOrgLimits(ctx context.Context, limit int32) (int, error) {
	if s.OnOrgLimit == nil {
		return 0, nil
	}
	all := rls.Maintenance(ctx, "avisar de los límites de interacción de organización vencidos") // idioma: no
	rows, err := s.q.ClaimExpiredOrgInteractionLimits(all, limit)
	if err != nil {
		return 0, err
	}
	n := 0
	var failed []error
	for _, r := range rows {
		if r.Superseded {
			continue
		}
		if err := s.tellOrgLimit(ctx, r.OrgID, "", time.Time{}); err != nil {
			failed = append(failed, err, s.q.UnclaimExpiredOrgInteractionLimit(context.WithoutCancel(all), r.ID))
			continue
		}
		n++
	}
	return n, errors.Join(failed...)
}
