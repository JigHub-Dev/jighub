package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

// SweepOrphansArgs repone lo que quedó esperando sin trabajo que lo mueva: entregas de webhooks «pendientes», importaciones y
// migraciones «vivas». Pasa si el proceso muere entre anotar y encolar, si «Reanudar» llega antes de que termine el trabajo
// anterior (la unicidad lo descarta) o si el último intento se va sin cerrar la fila.
type SweepOrphansArgs struct{}

// Kind implementa river.JobArgs.
func (SweepOrphansArgs) Kind() string { return "sweep_orphans" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepOrphansArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCare) }

const (
	orphanEvery = 5 * time.Minute
	// deliveryTooOld: una entrega más vieja ya no se reencola, se da por fallida (se puede reenviar a mano).
	deliveryTooOld = 24 * time.Hour
	// orphanAge es lo que se deja quieta una fila antes de darla por huérfana.
	orphanAge   = 5 * time.Minute
	orphanBatch = 500
)

// jobsOf es la subconsulta de los trabajos de una fila `t`: kind y campo de los argumentos.
const jobsOf = `SELECT 1 FROM river_job j WHERE j.kind = '%s' AND j.args->>'%s' = t.id::text AND `

const liveStates = `j.state IN ('available', 'pending', 'running', 'retryable', 'scheduled')`

// orphanSQL lista las filas de `table` en `states` sin trabajo vivo y dice si su trabajo se descartó después del último cambio.
func orphanSQL(table, states, since, kind, field string) string {
	of := fmt.Sprintf(jobsOf, kind, field)
	return `SELECT t.id, EXISTS (` + of + `j.state = 'discarded' AND j.finalized_at >= t.` + since + `) FROM ` + table + ` t
WHERE t.state IN (` + states + `) AND t.` + since + ` < now() - make_interval(secs => $1) AND NOT EXISTS (` + of + liveStates + `)
ORDER BY t.` + since + ` LIMIT $2`
}

type orphan struct {
	id        uuid.UUID
	discarded bool
}

func orphans(ctx context.Context, pool *pgxpool.Pool, sql string, age time.Duration) ([]orphan, error) {
	rows, err := pool.Query(ctx, sql, age.Seconds(), orphanBatch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []orphan
	for rows.Next() {
		var o orphan
		if err := rows.Scan(&o.id, &o.discarded); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

type sweepOrphansWorker struct {
	periodicDefaults[SweepOrphansArgs]
	pool                          *pgxpool.Pool
	webhooks, imports, migrations bool
}

func (w *sweepOrphansWorker) Work(ctx context.Context, _ *river.Job[SweepOrphansArgs]) error {
	rc := river.ClientFromContext[pgx.Tx](ctx)
	return w.sweep(ctx, orphanAge, func(ctx context.Context, args river.JobArgs) error {
		_, err := rc.Insert(ctx, args, nil)
		return err
	})
}

func (w *sweepOrphansWorker) sweep(ctx context.Context, age time.Duration, insert func(context.Context, river.JobArgs) error) error {
	q := store.New(w.pool)
	const gaveUp = "El trabajo falló y no pudo cerrarse. Reanúdala."
	// Las imágenes de issues que se subieron y nadie publicó (docs/diseno/IMAGENES-EN-ISSUES.md).
	if n, err := q.SweepIssueImages(ctx); err != nil {
		return err
	} else if n > 0 {
		slog.InfoContext(ctx, "trabajos: imágenes subidas y sin publicar borradas", "cuántas", n)
	}
	if w.webhooks {
		list, err := orphans(ctx, w.pool, orphanSQL("webhook_deliveries", "'pending'", "created_at", DeliverWebhookArgs{}.Kind(), "delivery_id"), age)
		if err != nil {
			return err
		}
		for _, o := range list {
			d, derr := q.GetDelivery(ctx, o.id)
			if derr == pgx.ErrNoRows {
				continue
			} else if derr != nil {
				return derr
			}
			if o.discarded || time.Since(d.CreatedAt.Time) > deliveryTooOld {
				err = q.FailDelivery(ctx, store.FailDeliveryParams{ID: o.id, Error: "no se pudo intentar la entrega"})
			} else {
				err = insert(ctx, DeliverWebhookArgs{DeliveryID: o.id})
			}
			if err != nil {
				return err
			}
		}
	}
	if w.imports {
		list, err := orphans(ctx, w.pool, orphanSQL("project_imports", "'queued', 'cloning', 'importing', 'registering'", "updated_at", ImportProjectArgs{}.Kind(), "import_id"), age)
		if err != nil {
			return err
		}
		for _, o := range list {
			if !o.discarded {
				err = insert(ctx, ImportProjectArgs{ImportID: o.id})
			} else {
				_, err = q.FinishImport(ctx, store.FinishImportParams{ID: o.id, State: onboarding.StFailed, Detail: gaveUp, ErrorCode: onboarding.CodeGit, Error: gaveUp})
			}
			if err != nil && err != pgx.ErrNoRows {
				return err
			}
			slog.Warn("trabajos: importación sin trabajo que la mueva", "importación", o.id, "cerrada", o.discarded)
		}
	}
	if w.migrations {
		list, err := orphans(ctx, w.pool, orphanSQL("migrations", "'queued', 'running', 'waiting'", "updated_at", MigrateArgs{}.Kind(), "migration_id"), age)
		if err != nil {
			return err
		}
		for _, o := range list {
			if !o.discarded {
				err = insert(ctx, MigrateArgs{MigrationID: o.id})
			} else {
				_, err = q.FinishMigration(ctx, store.FinishMigrationParams{ID: o.id, State: migrate.StFailed, Detail: gaveUp, ErrorCode: "interno", Error: gaveUp})
			}
			if err != nil && err != pgx.ErrNoRows {
				return err
			}
			slog.Warn("trabajos: migración sin trabajo que la mueva", "migración", o.id, "cerrada", o.discarded)
		}
		list, err = orphans(ctx, w.pool, orphanSQL("account_imports", "'running'", "updated_at", BringAccountArgs{}.Kind(), "batch_id"), age)
		if err != nil {
			return err
		}
		for _, o := range list {
			if !o.discarded {
				err = insert(ctx, BringAccountArgs{BatchID: o.id})
			} else {
				if err = q.FailAccountImportRepos(ctx, store.FailAccountImportReposParams{BatchID: o.id, Error: gaveUp}); err == nil {
					_, err = q.FinishAccountImport(ctx, store.FinishAccountImportParams{ID: o.id, State: migrate.BatchDone, Detail: gaveUp})
				}
			}
			if err != nil {
				return err
			}
			slog.Warn("trabajos: tanda de repositorios sin trabajo que la mueva", "tanda", o.id, "cerrada", o.discarded)
		}
	}
	return nil
}

func registerOrphans(workers *river.Workers, pool *pgxpool.Pool, webhooks, imports, migrations bool) *river.PeriodicJob {
	river.AddWorker(workers, &sweepOrphansWorker{pool: pool, webhooks: webhooks, imports: imports, migrations: migrations})
	return river.NewPeriodicJob(river.PeriodicInterval(orphanEvery),
		func() (river.JobArgs, *river.InsertOpts) { return SweepOrphansArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
