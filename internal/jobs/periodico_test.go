package jobs

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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
		RestackQueueLimit().MaxWorkers +
		TaskQueueLimit().MaxWorkers + 1 // y migraciones
	for _, l := range QueueLimits(true, 1) {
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
		SweepImportsArgs{}, SweepMigrationsArgs{}, SweepSpaceArgs{}, ProjectOrgsArgs{}, ExpireCIArgs{},
		PurgeTrashArgs{}, SweepOrphansArgs{}, SendPushArgs{}, RunAutomationsArgs{}, SweepExportsArgs{}, SweepLoadsArgs{},
		TickTasksArgs{}, CleanTasksArgs{}, AuditTickArgs{}, AuditSendArgs{}, ExpiryNoticesArgs{}, RetireAccessArgs{}, RetireInactiveArgs{},
		UpdateCheckArgs{}, FreezeSyncArgs{}, RestackSweepArgs{}, ReviewRemindersArgs{}, DeploymentTickArgs{}, PublishReleasesArgs{},
		MeterUsageArgs{}, StallAlertArgs{}} {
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

// Los periódicos sin latido, cada uno con su porqué. Uno nuevo late (latido.go) o se anota aquí.
var sinLatido = map[string]string{
	"rescue_silent":               "es quien rescata: no es único, uno huérfano no impide el siguiente",
	"watch_paths":                 "pendiente de Código",
	"watch_markers":               "pendiente de Comunidad",
	"watch_searches":              "pendiente de Código",
	"index_notes":                 "pendiente de Código",
	"access_review_reminders":     "pendiente de Cuentas",
	"scheduled_project_deletions": "pendiente de Cuentas",
}

func TestCadaPeriodicoLateOTieneMotivo(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var src strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src.Write(b)
	}
	kinds := map[string]string{}
	for _, m := range regexp.MustCompile(`func \((\w+)\) Kind\(\) string \{ return "([a-z_]+)" \}`).FindAllStringSubmatch(src.String(), -1) {
		kinds[m[1]] = m[2]
	}
	found := regexp.MustCompile(`func\(\) \(river\.JobArgs, \*river\.InsertOpts\) \{ return (\w+)\{\},`).FindAllStringSubmatch(src.String(), -1)
	if n := strings.Count(src.String(), "river.NewPeriodicJob("); n == 0 || n != len(found) {
		t.Fatalf("hay %d periódicos registrados y esta prueba reconoce %d: escribe el registro como los demás", n, len(found))
	}
	periodic := map[string]bool{}
	for _, m := range found {
		k := kinds[m[1]]
		periodic[k] = true
		if k == "" || late(k) == (sinLatido[k] != "") {
			t.Errorf("%s (%q): va en latidoKinds o latidoNuevos, o en sinLatido con su porqué, y no en los dos", m[1], k)
		}
	}
	for k := range sinLatido {
		if !periodic[k] {
			t.Errorf("sinLatido: %q no es un periódico", k)
		}
	}
	for k := range PlazoPeriodico {
		if !periodic[k] || !late(k) {
			t.Errorf("PlazoPeriodico: %q no es un periódico con latido", k)
		}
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
