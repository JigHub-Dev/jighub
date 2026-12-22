package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/jigd"
	"jighub/internal/relwatch"
	"jighub/internal/store"
)

// MarkerWatchArgs mira los marcadores que alguien espera que se muevan.
type MarkerWatchArgs struct{}

// Kind implementa river.JobArgs.
func (MarkerWatchArgs) Kind() string { return "watch_markers" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (MarkerWatchArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCode) }

type markerWatchWorker struct {
	periodicDefaults[MarkerWatchArgs]
	svc *relwatch.Service
}

func (w *markerWatchWorker) Work(ctx context.Context, _ *river.Job[MarkerWatchArgs]) error {
	return w.svc.Sweep(ctx)
}

func registerMarkerWatch(workers *river.Workers, q store.Querier, pool *pgxpool.Pool, jd *jigd.Client) *river.PeriodicJob {
	river.AddWorker(workers, &markerWatchWorker{svc: relwatch.New(pool, q, jd)})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return MarkerWatchArgs{}, nil }, nil)
}
