package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/onboarding"
)

// SweepImportsArgs borra las carpetas de trabajo viejas y deshace las altas desde plantilla que no terminaron. Lo dispara el
// reloj de River cada 10 minutos.
type SweepImportsArgs struct{}

// Kind identifica el trabajo en la cola.
func (SweepImportsArgs) Kind() string { return "sweep_imports" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepImportsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueLong) }

type sweepImportsWorker struct {
	periodicDefaults[SweepImportsArgs]
	svc *onboarding.Service
}

// Timeout: borrar de jig lo que dejó un alta incluye su respaldo, que pasa del minuto que River concede por omisión.
func (*sweepImportsWorker) Timeout(*river.Job[SweepImportsArgs]) time.Duration {
	return 30 * time.Minute
}

func (w *sweepImportsWorker) Work(ctx context.Context, _ *river.Job[SweepImportsArgs]) error {
	w.svc.Sweep(ctx)
	return nil
}

// WithOnboarding activa los trabajos del servicio de alta: el barrido y los envíos a repositorios externos.
func WithOnboarding(s *onboarding.Service) Option { return func(o *options) { o.onboarding = s } }

func registerSweep(workers *river.Workers, s *onboarding.Service) *river.PeriodicJob {
	river.AddWorker(workers, &sweepImportsWorker{svc: s})
	return river.NewPeriodicJob(
		river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return SweepImportsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)
}
