package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/caducidad"
	"jighub/internal/notify"
)

// ExpiryNoticesArgs avisa de las credenciales que caducan (internal/caducidad); lo dispara el reloj cada hora.
type ExpiryNoticesArgs struct{}

// Kind identifica el trabajo en la cola.
func (ExpiryNoticesArgs) Kind() string { return "expiry_notices" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (ExpiryNoticesArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueMail) }

type expiryNoticesWorker struct {
	periodicDefaults[ExpiryNoticesArgs]
	hub  *notify.Hub
	pool *pgxpool.Pool
}

func (w *expiryNoticesWorker) Work(ctx context.Context, _ *river.Job[ExpiryNoticesArgs]) error {
	now := time.Now()
	if err := caducidad.Settle(ctx, w.pool, now); err != nil {
		return err
	}
	n, err := caducidad.Publish(ctx, w.pool, w.hub, now, caducidad.PerPass)
	if n > 0 {
		slog.Info("avisos de credenciales que caducan", "cuántos", n)
	}
	return err
}

func registerExpiryNotices(workers *river.Workers, h *notify.Hub, pool *pgxpool.Pool) *river.PeriodicJob {
	river.AddWorker(workers, &expiryNoticesWorker{hub: h, pool: pool})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return ExpiryNoticesArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
