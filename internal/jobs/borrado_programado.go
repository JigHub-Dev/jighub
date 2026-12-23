package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// RunDeletionsArgs cumple los borrados programados de proyectos que ya vencieron; corre cada hora.
type RunDeletionsArgs struct{}

// Kind identifica el trabajo en la cola.
func (RunDeletionsArgs) Kind() string { return "scheduled_project_deletions" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (RunDeletionsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueLong) }

// DeletionRunner borra los proyectos cuyo plazo venció (web.Server).
type DeletionRunner interface {
	RunScheduledDeletions(ctx context.Context) error
}

type runDeletionsWorker struct {
	periodicDefaults[RunDeletionsArgs]
	r DeletionRunner
}

// Timeout: borrar en jig toma antes su respaldo.
func (*runDeletionsWorker) Timeout(*river.Job[RunDeletionsArgs]) time.Duration {
	return 30 * time.Minute
}

func (w *runDeletionsWorker) Work(ctx context.Context, _ *river.Job[RunDeletionsArgs]) error {
	return w.r.RunScheduledDeletions(ctx)
}

func registerScheduledDeletions(workers *river.Workers, r DeletionRunner) *river.PeriodicJob {
	river.AddWorker(workers, &runDeletionsWorker{r: r})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
		func() (river.JobArgs, *river.InsertOpts) { return RunDeletionsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}

// WithScheduledDeletions activa el borrado programado de proyectos.
func WithScheduledDeletions(r DeletionRunner) Option { return func(o *options) { o.deletions = r } }
