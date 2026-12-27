package issues

// Devolver varios de golpe los que agotaron sus intentos (docs/diseno/COLA-DE-AGENTES.md). Van por número, nunca «todos»: quien
// los devuelve tiene delante lo que se intentó en cada uno, que es lo que el lote de la lista de issues no enseña.

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const queueRetryMax = 100

// ErrQueueRetry: sin números, con demasiados o con alguno que no lo es.
var ErrQueueRetry = idioma.NuevoError(textos.IssuesEColaDevolver)

// QueueRetried dice qué pasó con cada número: los que vuelven a repartirse, los que no habían agotado sus intentos y los que
// no se pudieron devolver, con el porqué.
type QueueRetried struct {
	Done, Skipped []int
	Failed        map[int]error
}

// RetryExhausted devuelve a la cola, con intentos nuevos y la prioridad y lo que pedían, los agotados que se nombran. Quién
// puede (una persona con project.land) lo decide quien llama.
func (s *Service) RetryExhausted(ctx context.Context, p conv.Project, numbers []int, by uuid.UUID) (QueueRetried, error) {
	out := QueueRetried{Failed: map[int]error{}}
	nums := slices.Clone(numbers)
	slices.Sort(nums)
	nums = slices.Compact(nums)
	if len(nums) == 0 || len(nums) > queueRetryMax || nums[0] <= 0 {
		return out, ErrQueueRetry
	}
	items, err := s.Queue(ctx, p)
	if err != nil {
		return out, err
	}
	queued := make(map[int]QueueItem, len(items))
	for _, i := range items {
		queued[i.Number] = i
	}
	for _, n := range nums {
		i, in := queued[n]
		switch {
		case !in:
			out.Failed[n] = ErrNotQueued
		case !i.Exhausted():
			out.Skipped = append(out.Skipped, n)
		case i.Changed:
			out.Failed[n] = ErrQueueChanged
		default:
			if err := s.Enqueue(ctx, p, n, by, i.Priority); err != nil {
				out.Failed[n] = err
				continue
			}
			out.Done = append(out.Done, n)
		}
	}
	return out, nil
}
