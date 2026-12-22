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

// Espejo entrante (docs/ESPEJO-ENTRANTE.md).

// QueueMirror es la cola de las sincronizaciones de espejos: una por espejo a la vez y pocas en total.
const QueueMirror = "espejo"

// MirrorSyncArgs pide una sincronización del espejo. `Manual` dice si la pidió una persona («Traer ahora»); no cuenta para no duplicar.
type MirrorSyncArgs struct {
	MirrorID uuid.UUID `json:"mirror_id" river:"unique"`
	Manual   bool      `json:"manual"`
}

// Kind identifica el trabajo en la cola.
func (MirrorSyncArgs) Kind() string { return "mirror_sync" }

// InsertOpts: cola propia, 4 intentos (el último deja la corrida como fallida y espera al próximo intervalo) y sin duplicar mientras haya
// uno vivo para ese espejo.
func (MirrorSyncArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueMirror, MaxAttempts: 4,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// MirrorTickArgs encola los espejos a los que les toca sincronizar. Lo dispara el reloj de River cada minuto.
type MirrorTickArgs struct{}

// Kind identifica el trabajo en la cola.
func (MirrorTickArgs) Kind() string { return "mirror_tick" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (MirrorTickArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type mirrorSyncWorker struct {
	river.WorkerDefaults[MirrorSyncArgs]
	svc *onboarding.Service
}

// Timeout: traer un repositorio grande y entrar cientos de confirmaciones tarda más que el minuto de River por omisión.
func (*mirrorSyncWorker) Timeout(*river.Job[MirrorSyncArgs]) time.Duration { return 3 * time.Hour }

func (w *mirrorSyncWorker) Work(ctx context.Context, job *river.Job[MirrorSyncArgs]) error {
	err := w.svc.RunMirror(ctx, job.Args.MirrorID, job.Args.Manual, job.Attempt >= job.MaxAttempts)
	if errors.Is(err, onboarding.ErrPersonBusy) {
		return river.JobSnooze(15 * time.Second)
	}
	return err
}

type mirrorTickWorker struct {
	periodicDefaults[MirrorTickArgs]
	svc *onboarding.Service
}

func (w *mirrorTickWorker) Work(ctx context.Context, _ *river.Job[MirrorTickArgs]) error {
	ids, err := w.svc.DueMirrors(ctx)
	if err != nil {
		return err
	}
	rc := river.ClientFromContext[pgx.Tx](ctx)
	for _, id := range ids {
		if _, err := rc.Insert(ctx, MirrorSyncArgs{MirrorID: id}, nil); err != nil {
			slog.Warn("espejo: no se pudo encolar", "espejo", id, "error", err)
		}
	}
	return nil
}

func registerMirrors(workers *river.Workers, s *onboarding.Service) []*river.PeriodicJob {
	river.AddWorker(workers, &mirrorSyncWorker{svc: s})
	river.AddWorker(workers, &mirrorTickWorker{svc: s})
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return MirrorTickArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: false},
	)}
}

// EnqueueMirror pone una sincronización en la cola dentro de la transacción de quien la pide.
func EnqueueMirror(rc *river.Client[pgx.Tx]) func(ctx context.Context, tx pgx.Tx, id uuid.UUID, manual bool) error {
	return func(ctx context.Context, tx pgx.Tx, id uuid.UUID, manual bool) error {
		_, err := rc.InsertTx(ctx, tx, MirrorSyncArgs{MirrorID: id, Manual: manual}, nil)
		return err
	}
}
