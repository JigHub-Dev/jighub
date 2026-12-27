package issues

import (
	"context"
	"errors"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

var (
	// ErrQueuePerson: a la cola de agentes solo la llena y la vacía una persona (docs/diseno/COLA-DE-AGENTES.md).
	ErrQueuePerson = idioma.NuevoError(textos.IssuesEColaPersona)
	// ErrQueueChanged: en lote no se da por visto un texto que cambió, porque la lista no lo enseña.
	ErrQueueChanged = idioma.NuevoError(textos.IssuesEColaCambio)
)

// bulkQueue pone en la cola de agentes (do = queue, value = prioridad en palabras) o saca de ella (do = dequeue) los issues
// marcados. Lo que ya está en la cola con esa prioridad no se vuelve a poner. Quien llama ya comprobó project.land.
func (s *Service) bulkQueue(ctx context.Context, p conv.Project, numbers []int, actor conv.Actor, a BulkAction) BulkResult {
	res := BulkResult{Failed: map[int]string{}, Errs: map[int]error{}}
	fail := func(n int, err error) { res.Failed[n], res.Errs[n] = err.Error(), err }
	failAll := func(err error) BulkResult {
		for _, n := range numbers {
			fail(n, err)
		}
		return res
	}
	if actor.Kind == "agent" || actor.UserID == nil {
		return failAll(ErrQueuePerson)
	}
	priority := 0
	queued := map[int]QueueItem{}
	if a.Do == "queue" {
		var err error
		if priority, err = ParsePriority(a.Value); err != nil {
			return failAll(err)
		}
		items, err := s.Queue(ctx, p)
		if err != nil {
			return failAll(err)
		}
		for _, it := range items {
			queued[it.Number] = it
		}
	}
	for _, n := range numbers {
		var err error
		if a.Do == "dequeue" {
			err = s.Dequeue(ctx, p, n, actor)
		} else {
			it, in := queued[n]
			switch {
			case in && it.Changed:
				err = ErrQueueChanged
			case in && it.Exhausted():
				err = ErrQueueExhausted
			case in && it.Priority == priority:
				res.Skipped = append(res.Skipped, n)
				continue
			default:
				err = s.Enqueue(ctx, p, n, *actor.UserID, priority)
			}
		}
		switch {
		case err == nil:
			res.Done = append(res.Done, n)
		case errors.Is(err, ErrState), errors.Is(err, ErrNotQueued):
			res.Skipped = append(res.Skipped, n)
		default:
			fail(n, err)
		}
	}
	return res
}
