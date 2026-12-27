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
	"jighub/internal/store"
	"jighub/internal/textos"
)

// SweepOrphansArgs repone lo que quedó esperando sin trabajo que lo mueva: entregas de webhooks «pendientes» y migraciones
// «vivas». Pasa si el proceso muere entre anotar y encolar, si «Reanudar» llega antes de que termine el trabajo
// anterior (la unicidad lo descarta) o si el último intento se va sin cerrar la fila.
type SweepOrphansArgs struct{}

// Kind implementa river.JobArgs.
func (SweepOrphansArgs) Kind() string { return "sweep_orphans" }

// InsertOpts implementa river.JobArgsWithInsertOpts.
func (SweepOrphansArgs) InsertOpts() river.InsertOpts { return periodicOpts(QueueCommon) }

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
	pool                 *pgxpool.Pool
	webhooks, migrations bool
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
	gaveUp := textos.ProyectoBaseBTrabajoFallo.T(textos.ProyectoBaseBEnEspanol)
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
				err = q.FailDelivery(ctx, store.FailDeliveryParams{ID: o.id, Error: textos.ProyectoBaseBSinEntrega.T(textos.ProyectoBaseBEnEspanol)})
			} else {
				err = insert(ctx, DeliverWebhookArgs{DeliveryID: o.id})
			}
			if err != nil {
				return err
			}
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
	}
	return nil
}

func registerOrphans(workers *river.Workers, pool *pgxpool.Pool, webhooks, migrations bool) *river.PeriodicJob {
	river.AddWorker(workers, &sweepOrphansWorker{pool: pool, webhooks: webhooks, migrations: migrations})
	return river.NewPeriodicJob(river.PeriodicInterval(orphanEvery),
		func() (river.JobArgs, *river.InsertOpts) { return SweepOrphansArgs{}, nil },
		&river.PeriodicJobOpts{RunOnStart: true})
}
