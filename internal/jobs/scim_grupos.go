package jobs

import (
	"context"
	"log/slog"
	"time"

	"github.com/riverqueue/river"
)

// ScimGroupCompleter completa las altas de grupo SCIM que se cortaron a medias (accounts.Service).
type ScimGroupCompleter interface {
	CompleteScimGroups(ctx context.Context) (int, error)
}

// CompleteScimGroupsArgs completa esas altas; lo dispara el reloj cada cinco minutos.
type CompleteScimGroupsArgs struct{}

// Kind identifica el trabajo en la cola.
func (CompleteScimGroupsArgs) Kind() string { return "complete_scim_groups" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (CompleteScimGroupsArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueLong) }

type completeScimGroupsWorker struct {
	periodicDefaults[CompleteScimGroupsArgs]
	groups ScimGroupCompleter
}

// Timeout: un grupo grande va por muchas tandas y puede esperar su turno detrás de otro cambio.
func (*completeScimGroupsWorker) Timeout(*river.Job[CompleteScimGroupsArgs]) time.Duration {
	return 30 * time.Minute
}

func (w *completeScimGroupsWorker) Work(ctx context.Context, _ *river.Job[CompleteScimGroupsArgs]) error {
	n, err := w.groups.CompleteScimGroups(ctx)
	if n > 0 {
		slog.Info("altas de grupo SCIM completadas", "cuántas", n)
	}
	return err
}

// WithScimGroups activa que se completen las altas de grupo SCIM a medias.
func WithScimGroups(g ScimGroupCompleter) Option { return func(o *options) { o.scimGroups = g } }

func registerScimGroups(workers *river.Workers, g ScimGroupCompleter) *river.PeriodicJob {
	river.AddWorker(workers, &completeScimGroupsWorker{groups: g})
	return river.NewPeriodicJob(river.PeriodicInterval(5*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return CompleteScimGroupsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false})
}
