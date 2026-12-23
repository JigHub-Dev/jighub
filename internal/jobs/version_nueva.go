package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/novedad"
)

// UpdateCheckArgs pregunta si hay una versión nueva de jighub (internal/novedad). El reloj lo pide cada hora; la petición de
// fuera sale como mucho una vez al día, también tras reiniciar.
type UpdateCheckArgs struct{}

// Kind implementa river.JobArgs.
func (UpdateCheckArgs) Kind() string { return "check_update" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (UpdateCheckArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

// WithUpdateCheck activa el aviso de versión nueva. Con address vacía no hay trabajo y no se pide nada.
func WithUpdateCheck(address string) Option { return func(o *options) { o.updateURL = address } }

type updateCheckWorker struct {
	periodicDefaults[UpdateCheckArgs]
	pool    *pgxpool.Pool
	address string
}

// Work no devuelve el fallo de la consulta: reintentar no pediría nada hasta mañana, y que el otro lado no conteste no es una
// avería de la instalación.
func (w *updateCheckWorker) Work(ctx context.Context, _ *river.Job[UpdateCheckArgs]) error {
	if err := novedad.Check(ctx, w.pool, novedad.NewClient(), w.address); err != nil {
		slog.Warn("no se pudo saber si hay una versión nueva", "error", err)
	}
	return nil
}

func registerUpdateCheck(workers *river.Workers, pool *pgxpool.Pool, address string) *river.PeriodicJob {
	river.AddWorker(workers, &updateCheckWorker{pool: pool, address: address})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return UpdateCheckArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
