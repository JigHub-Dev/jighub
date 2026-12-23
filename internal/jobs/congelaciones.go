package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"
)

// FreezeSyncArgs es la pasada que iguala en jigd las ventanas de congelación (internal/congelacion/jig.go): reintenta lo que jig
// no tomó al momento y retira la excepción de los pases vencidos. Con un jigd que no anuncie `freeze_windows` no envía nada.
type FreezeSyncArgs struct{}

// Kind implementa river.JobArgs.
func (FreezeSyncArgs) Kind() string { return "freeze_sync" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (FreezeSyncArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

// FreezeSyncer es lo que hace la pasada; lo cumple *congelacion.Service.
type FreezeSyncer interface {
	SyncAll(ctx context.Context) error
}

// WithFreezeSync activa la pasada.
func WithFreezeSync(s FreezeSyncer) Option { return func(o *options) { o.freezes = s } }

type freezeSyncWorker struct {
	periodicDefaults[FreezeSyncArgs]
	s FreezeSyncer
}

func (w *freezeSyncWorker) Work(ctx context.Context, _ *river.Job[FreezeSyncArgs]) error {
	return w.s.SyncAll(ctx)
}

func registerFreezeSync(workers *river.Workers, s FreezeSyncer) *river.PeriodicJob {
	river.AddWorker(workers, &freezeSyncWorker{s: s})
	return river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return FreezeSyncArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
