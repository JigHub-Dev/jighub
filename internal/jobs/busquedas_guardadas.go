package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/jigd"
	"jighub/internal/searchwatch"
	"jighub/internal/store"
)

// SearchWatchArgs mira las búsquedas de código guardadas.
type SearchWatchArgs struct{}

// Kind implementa river.JobArgs.
func (SearchWatchArgs) Kind() string { return "watch_searches" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SearchWatchArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCode) }

type searchWatchWorker struct {
	periodicDefaults[SearchWatchArgs]
	svc *searchwatch.Service
}

func (w *searchWatchWorker) Work(ctx context.Context, _ *river.Job[SearchWatchArgs]) error {
	return w.svc.Sweep(ctx)
}

func registerSearchWatch(workers *river.Workers, q store.Querier, pool *pgxpool.Pool, jd *jigd.Client) *river.PeriodicJob {
	river.AddWorker(workers, &searchWatchWorker{svc: searchwatch.New(pool, q, jd)})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return SearchWatchArgs{}, nil }, nil)
}
