package jobs

// Lo mismo que «jighub admin colas», para quien administra sin entrar en el servidor (/admin, API, MCP y jh).

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

// RetryLimit es cuántos descartados se reintentan de una vez.
const RetryLimit = 500

// Control es lo que la web y la API pueden mirar y mover de las colas.
type Control interface {
	Queues(ctx context.Context) ([]QueueCount, error)
	Discarded(ctx context.Context, kind string, limit int) ([]Discarded, error)
	// Retry vuelve a poner en la cola los descartados de un tipo, o de todos (kind vacío), hasta RetryLimit.
	Retry(ctx context.Context, kind string) (retried, failed int, err error)
}

// PoolControl es Control sobre la base.
type PoolControl struct{ Pool *pgxpool.Pool }

func (c PoolControl) Queues(ctx context.Context) ([]QueueCount, error) { return Queues(ctx, c.Pool) }

func (c PoolControl) Discarded(ctx context.Context, kind string, limit int) ([]Discarded, error) {
	return ListDiscarded(ctx, c.Pool, kind, limit)
}

// Retry sigue con los demás si uno no se puede (ya tiene un gemelo en la cola, por ejemplo).
func (c PoolControl) Retry(ctx context.Context, kind string) (retried, failed int, err error) {
	list, err := ListDiscarded(ctx, c.Pool, kind, RetryLimit)
	if err != nil {
		return 0, 0, err
	}
	for _, d := range list {
		if Retry(ctx, c.Pool, d.ID) != nil {
			failed++
			continue
		}
		retried++
	}
	return retried, failed, nil
}
