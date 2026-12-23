package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/informeuso"
)

// MeterUsageArgs toma la foto diaria de uso de cada organización (internal/informeuso/medicion.go). El reloj lo pide cada
// hora y solo trabaja para las que aún no tienen la de hoy, así que un apagón de horas no pierde el día.
type MeterUsageArgs struct{}

// Kind implementa river.JobArgs.
func (MeterUsageArgs) Kind() string { return "meter_usage" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (MeterUsageArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

type meterUsageWorker struct {
	periodicDefaults[MeterUsageArgs]
	pool *pgxpool.Pool
}

func (w *meterUsageWorker) Work(ctx context.Context, _ *river.Job[MeterUsageArgs]) error {
	n, err := informeuso.Medir(ctx, w.pool, time.Now())
	if n > 0 {
		slog.Info("uso del día medido", "organizaciones", n)
	}
	return err
}

func registerUsageMeter(workers *river.Workers, pool *pgxpool.Pool) *river.PeriodicJob {
	river.AddWorker(workers, &meterUsageWorker{pool: pool})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return MeterUsageArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
