package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/automations"
)

// RunAutomationsArgs aplica las reglas de issues y tableros que toca mirar (internal/automations); lo dispara el reloj cada
// minuto y cada pasada está acotada.
type RunAutomationsArgs struct{}

// Kind identifica el trabajo en la cola.
func (RunAutomationsArgs) Kind() string { return "run_automations" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (RunAutomationsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

type runAutomationsWorker struct {
	periodicDefaults[RunAutomationsArgs]
	svc *automations.Service
}

// Timeout da margen a una pasada llena; lo que no quepa queda para la siguiente.
func (w *runAutomationsWorker) Timeout(*river.Job[RunAutomationsArgs]) time.Duration {
	return 5 * time.Minute
}

func (w *runAutomationsWorker) Work(ctx context.Context, _ *river.Job[RunAutomationsArgs]) error {
	n, err := w.svc.RunDue(ctx)
	if n > 0 {
		slog.Info("automatizaciones aplicadas", "acciones", n)
	}
	return err
}

// WithAutomations registra la pasada de las automatizaciones.
func WithAutomations(s *automations.Service) Option { return func(o *options) { o.automations = s } }

func registerAutomations(workers *river.Workers, svc *automations.Service) *river.PeriodicJob {
	river.AddWorker(workers, &runAutomationsWorker{svc: svc})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return RunAutomationsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
