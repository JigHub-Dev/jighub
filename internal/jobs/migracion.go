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

// InsertOpts: cola propia, 4 intentos (el último cierra la migración como fallida) y sin duplicar mientras haya uno vivo. Un trabajo
// pospuesto (límite de peticiones, importación del código en marcha) sigue vivo, así que Reanudar solo vale para una migración fallida.
func (MigrateArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue: QueueMigrate, MaxAttempts: 4,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
			rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}},
	}
}

// BringAccountArgs lleva una tanda de repositorios de una cuenta u organización (docs/diseno/traer-cuenta.md). Todo lo demás
// está en la fila `account_imports`.
type BringAccountArgs struct {
	BatchID uuid.UUID `json:"batch_id"`
}

// Kind identifica el trabajo en la cola.
func (BringAccountArgs) Kind() string { return "bring_account" }

// InsertOpts: la misma cola que las migraciones y sin duplicar mientras haya uno vivo.
func (BringAccountArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: QueueMigrate, MaxAttempts: 4, UniqueOpts: MigrateArgs{}.InsertOpts().UniqueOpts}
}

type bringAccountWorker struct {
	river.WorkerDefaults[BringAccountArgs]
	svc *migrate.Service
}

// Timeout: cada paso pide una migración o mira cómo va; listar y comprobar el origen puede tardar.
func (*bringAccountWorker) Timeout(*river.Job[BringAccountArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *bringAccountWorker) Work(ctx context.Context, job *river.Job[BringAccountArgs]) error {
	wait, err := w.svc.RunAccount(ctx, job.Args.BatchID, job.Attempt >= job.MaxAttempts)
	if err != nil {
		return err
	}
	if wait > 0 {
		return river.JobSnooze(wait)
	}
	return nil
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

func (w *migrateWorker) Work(ctx context.Context, job *river.Job[MigrateArgs]) error {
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
	river.AddWorker(workers, &bringAccountWorker{svc: s})
	river.AddWorker(workers, &sweepMigrationsWorker{svc: s})
	return []*river.PeriodicJob{river.NewPeriodicJob(
		river.PeriodicInterval(10*time.Minute),
		func() (river.JobArgs, *river.InsertOpts) { return SweepMigrationsArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true},
	)}
}

// EnqueueAccount pone una tanda en la cola dentro de la transacción de quien la empezó.
func EnqueueAccount(rc *river.Client[pgx.Tx]) func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		_, err := rc.InsertTx(ctx, tx, BringAccountArgs{BatchID: id}, nil)
		return err
	}
}

// EnqueueMigration pone una migración en la cola dentro de la transacción de quien la creó.
func EnqueueMigration(rc *river.Client[pgx.Tx]) func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	return func(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
		_, err := rc.InsertTx(ctx, tx, MigrateArgs{MigrationID: id}, nil)
		return err
	}
}
