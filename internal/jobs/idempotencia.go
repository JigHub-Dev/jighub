package jobs

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/idempotencia"
)

// PurgeIdempotencyArgs borra las `Idempotency-Key` caducadas de la API (internal/idempotencia). Lo caducado ya no vale; esto
// solo libera el sitio. Lo dispara el reloj de River cada 10 minutos.
type PurgeIdempotencyArgs struct{}

// Kind implementa river.JobArgs.
func (PurgeIdempotencyArgs) Kind() string { return "purge_idempotency_keys" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (PurgeIdempotencyArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

type purgeIdempotencyWorker struct {
	periodicDefaults[PurgeIdempotencyArgs]
	pool *pgxpool.Pool
}

func (w *purgeIdempotencyWorker) Work(ctx context.Context, _ *river.Job[PurgeIdempotencyArgs]) error {
	_, err := idempotencia.Purge(ctx, w.pool)
	return err
}

func registerPurgeIdempotency(workers *river.Workers, pool *pgxpool.Pool) *river.PeriodicJob {
	river.AddWorker(workers, &purgeIdempotencyWorker{pool: pool})
	return river.NewPeriodicJob(river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return PurgeIdempotencyArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
