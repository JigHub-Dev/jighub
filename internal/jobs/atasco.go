package jobs

import (
	"context"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/atasco"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// StallAlertArgs mira qué proyectos tienen el enjambre atascado (internal/atasco).
type StallAlertArgs struct{}

// Kind implementa river.JobArgs.
func (StallAlertArgs) Kind() string { return "stall_alerts" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (StallAlertArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

type stallAlertWorker struct {
	periodicDefaults[StallAlertArgs]
	svc *atasco.Service
}

// Timeout deja a la pasada todo el tiempo entre una y otra: pregunta a jig por cada proyecto activo.
func (w *stallAlertWorker) Timeout(*river.Job[StallAlertArgs]) time.Duration { return atasco.Every }

func (w *stallAlertWorker) Work(ctx context.Context, _ *river.Job[StallAlertArgs]) error {
	return w.svc.Sweep(ctx)
}

func registerStallAlerts(workers *river.Workers, q store.Querier, jd *jigd.Client, hub *notify.Hub) *river.PeriodicJob {
	river.AddWorker(workers, &stallAlertWorker{svc: &atasco.Service{Q: q, JD: jd, Hub: hub}})
	return river.NewPeriodicJob(river.PeriodicInterval(atasco.Every),
		func() (river.JobArgs, *river.InsertOpts) { return StallAlertArgs{}, nil }, nil)
}
