package issues

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// queueSweepProjects es cuántos proyectos con algo caducado se atienden por pasada; los demás, en la siguiente.
const queueSweepProjects = 200

// queueUnmatchedEvery es cada cuánto se busca lo que no puede tomar nadie; la pasada de fondo corre mucho más a menudo.
const queueUnmatchedEvery = 5 * time.Minute

// unmatchedSweep es por dónde va esa búsqueda en este proceso.
type unmatchedSweep struct {
	mu    sync.Mutex
	at    time.Time
	after uuid.UUID // el último proyecto mirado, si quedaron más
}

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
	// El tope de tiempo se pasa sin que nadie toque la cola (cola_tope.go).
	capped, err := s.q.QueueCapProjects(ctx, store.QueueCapProjectsParams{Now: queueTime(s.Now()), MaxRows: queueSweepProjects})
	if err != nil {
		return fmt.Errorf("cola: proyectos con tareas pasadas de su tope: %w", err)
	}
	for _, r := range capped {
		p := conv.Project{ID: r.ID, OrgID: r.OrgID, OrgSlug: r.OrgSlug, Slug: r.Slug}
		if err := s.expireQueue(ctx, p); err != nil {
			failed = append(failed, fmt.Errorf("cola de %s/%s: %w", p.OrgSlug, p.Slug, err))
		}
	}
	failed = append(failed, s.sweepUnmatched(ctx), s.sweepDrained(ctx))
	return errors.Join(failed...)
}

// sweepUnmatched avisa (OnQueueMove, MoveUnmatched) de lo que ningún agente puede tomar: una vez mientras siga así. Quién lo
// contó queda en la fila de la cola, así que dos procesos no lo dicen dos veces.
func (s *Service) sweepUnmatched(ctx context.Context) error {
	if s.OnQueueMove == nil || s.unmatched == nil {
		return nil
	}
	s.unmatched.mu.Lock()
	defer s.unmatched.mu.Unlock()
	now := s.Now()
	if s.unmatched.after == uuid.Nil && now.Sub(s.unmatched.at) < queueUnmatchedEvery {
		return nil
	}
	rows, err := s.q.QueueUnmatchedProjects(ctx, store.QueueUnmatchedProjectsParams{AddedBefore: queueTime(now.Add(-queueAskGrace)),
		After: s.unmatched.after, MaxRows: queueSweepProjects})
	if err != nil {
		return fmt.Errorf("cola: proyectos con algo esperando: %w", err)
	}
	s.unmatched.at, s.unmatched.after = now, uuid.Nil
	if len(rows) == queueSweepProjects {
		s.unmatched.after = rows[len(rows)-1].ID
	}
	var failed []error
	for _, r := range rows {
		p := conv.Project{ID: r.ID, OrgID: r.OrgID, OrgSlug: r.OrgSlug, Slug: r.Slug}
		if err := s.tellUnmatched(ctx, p, now); err != nil {
			failed = append(failed, fmt.Errorf("cola de %s/%s: %w", p.OrgSlug, p.Slug, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) tellUnmatched(ctx context.Context, p conv.Project, now time.Time) error {
	items, err := QueueUnmatched(ctx, s.q, s.QueueAccess, p.ID, now)
	if err != nil {
		return err
	}
	numbers := make([]int32, 0, len(items))
	why := map[int32]string{}
	for _, i := range items {
		n := int32(i.Number)
		numbers = append(numbers, n)
		why[n] = ReasonNoneCan
		if i.Unmatched == unmatchedNobody {
			why[n] = ReasonNobodyAsked
		}
	}
	// Lo que ya puede tomar alguien se olvida: si vuelve a quedarse sin nadie, se cuenta otra vez.
	if err := s.q.QueueUnmatchedForget(ctx, store.QueueUnmatchedForgetParams{ProjectID: p.ID, Numbers: numbers}); err != nil {
		return err
	}
	if len(numbers) == 0 {
		return nil
	}
	told, err := s.q.QueueUnmatchedTell(ctx, store.QueueUnmatchedTellParams{Now: queueTime(now), ProjectID: p.ID, Numbers: numbers})
	if err != nil {
		return err
	}
	for _, n := range told {
		s.queueMoved(ctx, p, QueueMove{Number: int(n), Kind: MoveUnmatched, Reason: why[n]})
	}
	return nil
}
