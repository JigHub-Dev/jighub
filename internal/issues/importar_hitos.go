package issues

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// EnsureMilestone deja en el proyecto el hito de origen (con su descripción, su fecha y su estado) si todavía no hay uno con ese
// título (sin distinguir mayúsculas). Si ya estaba no lo toca: en jighub alguien pudo editarlo. Devuelve si lo creó. Lo usa la
// migración completa (internal/migrate) para traer también los hitos que ningún issue usa.
func (s *Service) EnsureMilestone(ctx context.Context, p conv.Project, m ImportMilestone, by string) (created bool, err error) {
	title := cleanMilestoneTitle(m.Title)
	if title == "" {
		return false, nil
	}
	if _, err := s.q.GetMilestoneByTitle(ctx, store.GetMilestoneByTitleParams{ProjectID: p.ID, Lower: title}); err == nil {
		return false, nil
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if _, err := s.importMilestoneID(ctx, p, &m, by); err != nil {
		return false, err
	}
	return true, nil
}
