package jobs

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/onboarding"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md). Cola propia: un envío lento no retrasa al espejo entrante.

// QueuePush es la cola de los envíos a repositorios externos; pushWorkers, cuántos a la vez por proceso.
const (
	QueuePush   = "envio"
	pushWorkers = 1 // no caben más en el pool (TestLasColasCabenEnElPool)
)

// PushMirrorArgs pide un envío. El argumento se llama como en el espejo entrante para que el latido lo libere igual.
// `Manual`: lo pidió una persona.
type PushMirrorArgs struct {
	MirrorID uuid.UUID `json:"mirror_id" river:"unique"`
	Manual   bool      `json:"manual"`
}

// Kind identifica el trabajo en la cola.
func (PushMirrorArgs) Kind() string { return "push_mirror" }

// InsertOpts: un solo intento (la espera entre fallos la lleva la fila) y sin duplicar mientras haya uno vivo para ese destino.
func (PushMirrorArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueuePush, MaxAttempts: 1,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// PushTickArgs mira cada minuto qué proyectos avanzaron y encola sus envíos.
type PushTickArgs struct{}

// Kind identifica el trabajo en la cola.
func (PushTickArgs) Kind() string { return "push_mirror_tick" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (PushTickArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type pushMirrorWorker struct {
	river.WorkerDefaults[PushMirrorArgs]
	svc *onboarding.Service
}

// Timeout: exportar y empujar por primera vez una historia larga tarda más que el minuto de River por omisión.
func (*pushMirrorWorker) Timeout(*river.Job[PushMirrorArgs]) time.Duration { return 45 * time.Minute }

func (w *pushMirrorWorker) Work(ctx context.Context, job *river.Job[PushMirrorArgs]) error {
	err := w.svc.RunPushMirror(ctx, job.Args.MirrorID, job.Args.Manual)
	if errors.Is(err, onboarding.ErrPersonBusy) {
		return river.JobSnooze(15 * time.Second)
	}
	return err
}

type pushTickWorker struct {
	periodicDefaults[PushTickArgs]
	svc *onboarding.Service
}

func (w *pushTickWorker) Work(ctx context.Context, _ *river.Job[PushTickArgs]) error {
	ids, err := w.svc.DuePushMirrors(ctx)
	if err != nil {
		return err
	}
	rc := river.ClientFromContext[pgx.Tx](ctx)
	for _, id := range ids {
		if _, err := rc.Insert(ctx, PushMirrorArgs{MirrorID: id}, nil); err != nil {
			slog.Warn("envío: no se pudo encolar", "envío", id, "error", err)
		}
	}
	return nil
}

func registerPushMirrors(workers *river.Workers, s *onboarding.Service) []*river.PeriodicJob {
	river.AddWorker(workers, &pushMirrorWorker{svc: s})
	river.AddWorker(workers, &pushTickWorker{svc: s})
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return PushTickArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false},
	)}
}

// EnqueuePushMirror pone un envío en la cola dentro de la transacción de quien lo pide.
func EnqueuePushMirror(rc *river.Client[pgx.Tx]) func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		_, err := rc.InsertTx(ctx, tx, PushMirrorArgs{MirrorID: id, Manual: true}, nil)
		return err
	}
}
