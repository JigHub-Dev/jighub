package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/migrate"
)

// QueueMigrate es la cola de las migraciones desde otro sistema: pocas a la vez, porque cada una gasta el límite de peticiones del origen.
const QueueMigrate = "migrar"

// MigrateArgs pide hacer (o seguir) una migración. Todo lo demás está en la fila `migrations`.
type MigrateArgs struct {
	MigrationID uuid.UUID `json:"migration_id"`
}

// Kind identifica el trabajo en la cola.
func (MigrateArgs) Kind() string { return "migrate_project" }

// InsertOpts: cola propia, hasta 8 intentos (el último cierra la migración como fallida; solo un origen que no contesta los gasta
// todos) y sin duplicar mientras haya uno vivo. Un trabajo pospuesto (límite de peticiones) sigue vivo, así que Reanudar solo vale para una migración fallida.
func (MigrateArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueMigrate, MaxAttempts: 8,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// SweepMigrationsArgs borra los tokens vencidos. Lo dispara el reloj de River cada 10 minutos.
type SweepMigrationsArgs struct{}

// Kind identifica el trabajo en la cola.
func (SweepMigrationsArgs) Kind() string { return "sweep_migrations" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepMigrationsArgs) InsertOpts() river.InsertOpts { return periodicOpts("") }

type migrateWorker struct {
	river.WorkerDefaults[MigrateArgs]
	svc *migrate.Service
}

// Timeout: migrar un repositorio grande con su límite de peticiones tarda mucho más que el minuto que River concede por omisión.
func (*migrateWorker) Timeout(*river.Job[MigrateArgs]) time.Duration { return 6 * time.Hour }

// migrateBackoff es lo que se espera tras cada intento fallido: en total aguanta un corte de unas dos horas.
var migrateBackoff = []time.Duration{15 * time.Second, time.Minute, 5 * time.Minute, 15 * time.Minute, 30 * time.Minute, 30 * time.Minute, 30 * time.Minute}

// NextRetry implementa river.Worker.
func (*migrateWorker) NextRetry(job *river.Job[MigrateArgs]) time.Time {
	return time.Now().Add(migrateBackoff[min(max(len(job.Errors)-1, 0), len(migrateBackoff)-1)])
}

func (w *migrateWorker) Work(ctx context.Context, job *river.Job[MigrateArgs]) error {
	ctx = migrate.WithAttempt(ctx, job.Attempt)
	wait, err := w.svc.Run(migrate.WithQueuedAt(ctx, job.CreatedAt), job.Args.MigrationID, job.Attempt >= job.MaxAttempts)
	if err != nil {
		return err
	}
	if wait > 0 {
		return river.JobSnooze(wait)
	}
	return nil
}

type sweepMigrationsWorker struct {
	periodicDefaults[SweepMigrationsArgs]
	svc *migrate.Service
}

func (w *sweepMigrationsWorker) Work(ctx context.Context, _ *river.Job[SweepMigrationsArgs]) error {
	w.svc.Sweep(ctx)
	return nil
}

// WithMigrations activa las migraciones desde otro sistema.
func WithMigrations(s *migrate.Service) Option { return func(o *options) { o.migrations = s } }

func registerMigrations(workers *river.Workers, s *migrate.Service) []*river.PeriodicJob {
	river.AddWorker(workers, &migrateWorker{svc: s})
	river.AddWorker(workers, &sweepMigrationsWorker{svc: s})
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return SweepMigrationsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)}
}

// EnqueueMigration pone una migración en la cola dentro de la transacción de quien la creó.
func EnqueueMigration(rc *river.Client[pgx.Tx]) func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		_, err := rc.InsertTx(ctx, tx, MigrateArgs{MigrationID: id}, nil)
		return err
	}
}
