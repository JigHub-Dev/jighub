package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/jigd"
	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

// CodeWatchArgs mira las funciones y líneas que alguien sigue.
type CodeWatchArgs struct{}

// Kind implementa river.JobArgs.
func (CodeWatchArgs) Kind() string { return "watch_code" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (CodeWatchArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCode) }

type codeWatchWorker struct {
	periodicDefaults[CodeWatchArgs]
	svc *pathwatch.CodeService
}

func (w *codeWatchWorker) Work(ctx context.Context, _ *river.Job[CodeWatchArgs]) error {
	return w.svc.Sweep(ctx)
}

func registerCodeWatch(workers *river.Workers, q store.Querier, pool *pgxpool.Pool, jd *jigd.Client) *river.PeriodicJob {
	river.AddWorker(workers, &codeWatchWorker{svc: pathwatch.NewCode(pool, q, jd)})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return CodeWatchArgs{}, nil }, nil)
}
