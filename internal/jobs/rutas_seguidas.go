package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

// PathWatchArgs mira las rutas que alguien sigue.
type PathWatchArgs struct{}

// Kind implementa river.JobArgs.
func (PathWatchArgs) Kind() string { return "watch_paths" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (PathWatchArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCode) }

type pathWatchWorker struct {
	periodicDefaults[PathWatchArgs]
	svc *pathwatch.Service
}

func (w *pathWatchWorker) Work(ctx context.Context, _ *river.Job[PathWatchArgs]) error {
	return w.svc.Sweep(ctx)
}

func registerPathWatch(workers *river.Workers, q store.Querier, pool *pgxpool.Pool) *river.PeriodicJob {
	river.AddWorker(workers, &pathWatchWorker{svc: pathwatch.New(pool, q)})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return PathWatchArgs{}, nil }, nil)
}
