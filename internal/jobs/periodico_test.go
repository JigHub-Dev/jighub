package jobs

import (
	"context"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"jighub/internal/db"
	"jighub/internal/dbtest"
)

// Todas las colas menos las de webhooks y auditoría (envían sin conexión tomada), con la configuración por omisión, dejan conexiones del pool para la web.
func TestLasColasCabenEnElPool(t *testing.T) {
	const webReserve = 3
	sum := CopyQueueLimit().MaxWorkers + ExportQueueLimit().MaxWorkers + AutoMergeQueueLimit().MaxWorkers +
		TaskQueueLimit().MaxWorkers + 1 // y migraciones
	for _, l := range QueueLimits(1, 1) {
		if l.Name != QueueWebhooks && l.Name != QueueAudit {
			sum += l.MaxWorkers
		}
	}
	if sum > db.DefaultMaxConns-webReserve {
		t.Fatalf("las colas pueden tomar %d de %d conexiones", sum, db.DefaultMaxConns)
	}
}

func TestLosDelRelojNoSeAcumulan(t *testing.T) {
	type args interface {
		river.JobArgs
		river.JobArgsWithInsertOpts
	}
	for _, a := range []args{RefreshAllArgs{}, FlushMailArgs{}, SecurityNoticesArgs{}, PurgeWebhooksArgs{},
		SweepImportsArgs{}, SweepMigrationsArgs{}, MirrorTickArgs{}, SweepSpaceArgs{}, ProjectOrgsArgs{}, ExpireCIArgs{},
		PurgeTrashArgs{}, SweepOrphansArgs{}, SendPushArgs{}, RunAutomationsArgs{}, SweepExportsArgs{}, SweepLoadsArgs{},
		TickTasksArgs{}, CleanTasksArgs{}, AuditTickArgs{}, AuditSendArgs{}, ExpiryNoticesArgs{}, RetireAccessArgs{},
		UpdateCheckArgs{}, FreezeSyncArgs{}} {
		o := a.InsertOpts()
		if o.MaxAttempts != periodicAttempts || len(o.UniqueOpts.ByState) != 5 || !late(a.Kind()) {
			t.Errorf("%s: %+v", a.Kind(), o)
		}
	}
	if q := (SecurityNoticesArgs{}).InsertOpts().Queue; q != QueueMail {
		t.Errorf("avisos de seguridad en %q", q)
	}
	if q := (FlushMailArgs{}).InsertOpts().Queue; q != QueueMail {
		t.Errorf("correo en %q", q)
	}
}

// Un trabajo que tumba el proceso vuelve dos veces; a la tercera se descarta y uno igual no corre.
func TestElQueTumbaElProcesoSeAparta(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	var id int64
	if err := pool.QueryRow(ctx, `INSERT INTO river_job (kind, state, attempt, max_attempts, attempted_at, args, metadata, queue)
VALUES ('index_code', 'running', 1, 5, now() - interval '10 minutes', '{"tx": 1}', '{"latido": 1}', 'indexar') RETURNING id`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"retryable", "retryable", "discarded"} {
		if i > 0 {
			if _, err := pool.Exec(ctx, `UPDATE river_job SET state = 'running' WHERE id = $1`, id); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := rescueSilent(ctx, pool, time.Minute); err != nil {
			t.Fatal(err)
		}
		var state string
		if err := pool.QueryRow(ctx, `SELECT state FROM river_job WHERE id = $1`, id).Scan(&state); err != nil || state != want {
			t.Fatalf("caída %d: %q, %v; quería %q", i+1, state, err, want)
		}
	}
}
