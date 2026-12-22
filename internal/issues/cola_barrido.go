package issues

import (
	"context"
	"errors"
	"fmt"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// queueSweepProjects es cuántos proyectos con algo caducado se atienden por pasada; los demás, en la siguiente.
const queueSweepProjects = 200

// SweepQueue devuelve a la cola, en toda la instalación, lo que pasó su plazo sin que nadie haya vuelto a mirar: sin esto, la
// ficha del issue seguiría enseñando asignado a un agente que ya no está. Un proyecto que falla no detiene a los demás.
func (s *Service) SweepQueue(ctx context.Context) error {
	rows, err := s.q.QueueExpiredProjects(ctx, store.QueueExpiredProjectsParams{Now: queueTime(s.Now()), MaxRows: queueSweepProjects})
	if err != nil {
		return fmt.Errorf("cola: proyectos con plazos vencidos: %w", err)
	}
	var failed []error
	for _, r := range rows {
		p := conv.Project{ID: r.ID, OrgID: r.OrgID, OrgSlug: r.OrgSlug, Slug: r.Slug}
		if err := s.expireQueue(ctx, p); err != nil {
			failed = append(failed, fmt.Errorf("cola de %s/%s: %w", p.OrgSlug, p.Slug, err))
		}
	}
	return errors.Join(failed...)
}
