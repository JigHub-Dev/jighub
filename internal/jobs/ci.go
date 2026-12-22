package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/authz"
	"jighub/internal/citrust"
	"jighub/internal/store"
)

// ExpireCIArgs repasa las políticas de CI vigentes y caduca las de quien ya no puede; lo dispara el reloj cada minuto.
type ExpireCIArgs struct{}

// Kind identifica el trabajo en la cola.
func (ExpireCIArgs) Kind() string { return "expire_stale_ci" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (ExpireCIArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type expireCIWorker struct {
	periodicDefaults[ExpireCIArgs]
	q store.Querier
}

func (w *expireCIWorker) Work(ctx context.Context, _ *river.Job[ExpireCIArgs]) error {
	n, err := citrust.ExpireStale(ctx, w.q, authz.New(w.q), nil)
	if n > 0 {
		slog.Info("políticas de CI caducadas: quien respondía por ellas ya no puede", "cuántas", n)
	}
	return err
}

func registerCIExpiry(workers *river.Workers, q store.Querier) *river.PeriodicJob {
	river.AddWorker(workers, &expireCIWorker{q: q})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return ExpireCIArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
