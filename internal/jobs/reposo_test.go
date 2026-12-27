package jobs

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river/rivertype"

	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// fila mete una fila con lo que se dice y, en lo obligatorio que falte, un valor cualquiera de su tipo. Va a una tabla temporal con
// las mismas columnas, que tapa a la de verdad en esta transacción: sin claves ajenas ni disparadores, no hace falta lo que la rodea.
func fila(t *testing.T, tx pgx.Tx, tabla string, con map[string]string) {
	t.Helper()
	ctx := context.Background()
	rows, err := tx.Query(ctx, `SELECT column_name, udt_name FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1
		AND is_nullable = 'NO' AND column_default IS NULL AND is_identity = 'NO' AND is_generated = 'NEVER'`, tabla)
	if err != nil {
		t.Fatal(err)
	}
	valores := map[string]string{}
	var col, tipo string
	if _, err := pgx.ForEachRow(rows, []any{&col, &tipo}, func() error {
		switch tipo {
		case "uuid":
			valores[col] = "gen_random_uuid()"
		case "text", "citext", "varchar":
			valores[col] = "'x'"
		case "timestamptz":
			valores[col] = "now()"
		case "date":
			valores[col] = "current_date"
		case "bool":
			valores[col] = "false"
		case "bytea":
			valores[col] = "'\\x00'"
		case "jsonb":
			valores[col] = "'{}'"
		default:
			valores[col] = "1"
			if strings.HasPrefix(tipo, "_") {
				valores[col] = "'{}'"
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for c, v := range con {
		valores[c] = v
	}
	var cols, vals []string
	for c, v := range valores {
		cols, vals = append(cols, c), append(vals, v)
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf("CREATE TEMP TABLE %[1]s (LIKE %[1]s INCLUDING DEFAULTS INCLUDING GENERATED INCLUDING IDENTITY) ON COMMIT DROP", tabla)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)", tabla, strings.Join(cols, ", "), strings.Join(vals, ", "))); err != nil {
		t.Fatalf("%s: %v", tabla, err)
	}
}

type filaDe struct {
	tabla string
	con   map[string]string
}

const unID = "'00000000-0000-0000-0000-0000000000aa'"

// Cada pasada periódica se encola a su hora si hay algo de lo que hace, y no si no hay nada.
func TestLaCompuertaVeLoQueHayQueHacer(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	mirar := func(q interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	}) (hay []string) {
		t.Helper()
		if err := q.QueryRow(ctx, compuertaSQL, "https://jighub.test").Scan(&hay); err != nil {
			t.Fatal(err)
		}
		return hay
	}
	if hay := mirar(pool); len(hay) != 0 {
		t.Fatalf("sin nada que hacer se encolan %q", hay)
	}
	ya, luego := "now() - interval '1 second'", "now() + interval '1 hour'"
	type m = map[string]string
	probados := map[string]bool{}
	for _, c := range []struct {
		kind  string
		hay   bool
		filas []filaDe
	}{
		{PushTickArgs{}.Kind(), true, []filaDe{{"project_push_mirrors", m{"status": "'activo'", "next_run_at": ya}}}},
		{PushTickArgs{}.Kind(), false, []filaDe{{"project_push_mirrors", m{"status": "'activo'", "next_run_at": luego}}}},
		{PushTickArgs{}.Kind(), true, []filaDe{{"project_push_mirrors", m{"status": "'pausado'", "failures": "-1"}}}},
		{PublishReleasesArgs{}.Kind(), true, []filaDe{{"releases", m{"state": "'draft'", "publish_at": ya}}}},
		{PublishReleasesArgs{}.Kind(), false, []filaDe{{"releases", m{"state": "'draft'", "publish_at": luego}}}},
		{DeploymentTickArgs{}.Kind(), true, []filaDe{{"deployments", m{"state": "'pedido'"}}}},
		{DeploymentTickArgs{}.Kind(), true, []filaDe{{"environments", m{"auto_rollback": "true"}}}},
		{TickTasksArgs{}.Kind(), true, []filaDe{{"task_runs", m{"state": "'queued'"}}}},
		{TickTasksArgs{}.Kind(), true, []filaDe{{"runners", m{"id": unID}}, {"runner_projects", m{"runner_id": unID}}}},
		{ProjectOrgsArgs{}.Kind(), true, []filaDe{{"projects", nil}}},
		{ProjectOrgsArgs{}.Kind(), false, []filaDe{{"projects", m{"org_id": unID, "jig_org": "'https://jighub.test org:org:' || " + unID}}}},
		{ProjectOrgsArgs{}.Kind(), true, []filaDe{{"project_redirects", nil}}},
		{FreezeSyncArgs{}.Kind(), true, []filaDe{{"freeze_windows", m{"starts_at": ya, "ends_at": luego}}}},
		{FreezeSyncArgs{}.Kind(), true, []filaDe{{"freeze_windows", m{"starts_at": "now() - interval '2 hours'", "ends_at": ya, "repeat_weekly": "true"}}}},
		{FreezeSyncArgs{}.Kind(), false, []filaDe{{"freeze_windows", m{"starts_at": "now() - interval '2 hours'", "ends_at": ya}}}},
		{RetireAccessArgs{}.Kind(), true, []filaDe{{"project_roles", m{"user_id": unID, "expires_at": ya, "role": "'read'"}}}},
		{RetireAccessArgs{}.Kind(), true, []filaDe{{"interaction_limits", m{"expires_at": ya}}}},
		{RetireAccessArgs{}.Kind(), true, []filaDe{{"org_interaction_limits", m{"expires_at": ya}}}},
		{RetireAccessArgs{}.Kind(), true, []filaDe{{"org_blocks", m{"expires_at": ya}}}},
		{ExpireCIArgs{}.Kind(), true, []filaDe{{"trust_policies", m{"expires_at": luego, "created_by": unID}}}},
		{RunAutomationsArgs{}.Kind(), true, []filaDe{{"automation_rules", nil}}},
		{RunAutomationsArgs{}.Kind(), true, []filaDe{{"recurring_issues", nil}}},
		{SearchWatchArgs{}.Kind(), true, []filaDe{{"code_searches", nil}}},
		{CodeWatchArgs{}.Kind(), true, []filaDe{{"code_watches", m{"project_id": unID, "tx": "1"}}, {"trunk_index_state", m{"project_id": unID, "touch_tip": "2"}}}},
		{PathWatchArgs{}.Kind(), true, []filaDe{{"path_watches", m{"project_id": unID, "tx": "1"}}, {"trunk_index_state", m{"project_id": unID, "touch_tip": "2"}}}},
		{PathWatchArgs{}.Kind(), false, []filaDe{{"path_watches", m{"project_id": unID, "tx": "2"}}, {"trunk_index_state", m{"project_id": unID, "touch_tip": "2"}}}},
		{MarkerWatchArgs{}.Kind(), true, []filaDe{{"release_watches", m{"marker": "'estable'"}}}},
		{MarkerWatchArgs{}.Kind(), true, []filaDe{{"release_fixes_pending", nil}}},
		{MarkerWatchArgs{}.Kind(), true, []filaDe{{"release_notices_pending", nil}}},
		{AuditTickArgs{}.Kind(), true, []filaDe{{"audit_streams", nil}}},
		{SendPushArgs{}.Kind(), true, []filaDe{{"push_devices", m{"user_id": unID, "next_at": ya, "seen_until": "now() - interval '1 minute'"}}, {"notifications", m{"user_id": unID, "updated_at": "now()"}}}},
		{SendPushArgs{}.Kind(), true, []filaDe{{"push_devices", m{"user_id": unID, "next_at": ya, "seen_until": "now() - interval '1 minute'"}}, {"conv_notices", m{"recipient_user_id": unID, "created_at": "now()"}}}},
		{SendPushArgs{}.Kind(), false, []filaDe{{"push_devices", m{"user_id": unID, "next_at": ya, "seen_until": "now()"}}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"audit_events", nil}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"oauth_org_requests", nil}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"token_sightings", nil}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"agent_questions", m{"state": "'waiting'", "expires_at": ya}}}},
		{SecurityNoticesArgs{}.Kind(), false, []filaDe{{"agent_questions", m{"state": "'waiting'", "expires_at": luego}}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"issue_queue", nil}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"issue_queue_drain", m{"armed": "true"}}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"issue_filter_alerts", m{"checked_at": "now() - interval '1 hour'"}}}},
		{SecurityNoticesArgs{}.Kind(), true, []filaDe{{"issues", m{"due_on": "(now() AT TIME ZONE 'utc')::date + 1"}}}},
		{SecurityNoticesArgs{}.Kind(), false, []filaDe{{"issues", m{"due_on": "(now() AT TIME ZONE 'utc')::date + 30"}}}},
	} {
		t.Run(c.kind+"/"+c.filas[0].tabla, func(t *testing.T) {
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			for _, f := range c.filas {
				fila(t, tx, f.tabla, f.con)
			}
			if hay := slices.Contains(mirar(tx), c.kind); hay != c.hay {
				t.Errorf("con %v: hay = %v", c.filas, hay)
			}
		})
		probados[c.kind] = probados[c.kind] || c.hay
	}
	for kind := range conAlgo {
		if !probados[kind] {
			t.Errorf("%s: sin un caso con algo que hacer", kind)
		}
	}
}

// Sin nada que hacer, las pasadas de una misma hora cuestan una consulta entre todas; al arrancar y cada compuertaCada se
// encolan igual, y también si no se puede saber.
func TestLaCompuertaPreguntaUnaVezPorTodas(t *testing.T) {
	pool, consultas := dbtest.Contado(t, dbtest.Pool(t))
	c := &compuerta{pool: pool}
	encoladas := func(at time.Time) (n int) {
		for kind := range conAlgo {
			if c.toca(kind, at) {
				n++
			}
		}
		return n
	}
	now := time.Now()
	if n := encoladas(now); n != len(conAlgo) {
		t.Fatalf("al arrancar se encolan %d de %d", n, len(conAlgo))
	}
	consultas.Tomar("")
	if n := encoladas(now.Add(time.Minute)); n != 0 {
		t.Fatalf("al minuto, sin nada que hacer, se encolan %d", n)
	}
	if q := consultas.Tomar(""); len(q) != 1 {
		t.Fatalf("mirar por todas costó %d consultas", len(q))
	}
	if n := encoladas(now.Add(compuertaCada)); n != len(conAlgo) {
		t.Fatalf("en la pasada de red se encolan %d", n)
	}
	pool.Close()
	if n := encoladas(now.Add(compuertaCada + time.Minute)); n != len(conAlgo) {
		t.Fatalf("sin poder preguntar se encolan %d", n)
	}
}

// Un trabajo que acaba enseguida no escribe latidos, y solo el primero de cada minuto mira si hay alguno apartado.
func TestUnTrabajoCortoNoEscribe(t *testing.T) {
	pool, consultas := dbtest.Contado(t, dbtest.Pool(t))
	m := &latidoMiddleware{pool: pool, ap: &apartados{}}
	for i := range 10 {
		if err := m.Work(context.Background(), &rivertype.JobRow{ID: int64(i), Kind: RefreshAllArgs{}.Kind(), EncodedArgs: []byte("{}")},
			func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if q := consultas.Tomar(""); len(q) > 1 {
		t.Fatalf("10 trabajos cortos hicieron %d consultas: %q", len(q), q)
	}
}

// La sonda de atasco mira todas las colas en una consulta.
func TestLaSondaDeAtascoPreguntaUnaVez(t *testing.T) {
	pool, consultas := dbtest.Contado(t, dbtest.Pool(t))
	probe := StallProbe(pool, QueueLimits(1), 3*time.Minute)
	if stalled, err := probe(context.Background()); err != nil || stalled {
		t.Fatalf("vacía: %v, %v", stalled, err)
	}
	if q := consultas.Tomar(""); len(q) != 1 {
		t.Fatalf("hizo %d consultas", len(q))
	}
}

// Con pool propio, River pregunta por él y no por el de las páginas: sus colas preguntan todas a la vez, y en el de las páginas eso
// mantendría abierta una conexión por cola.
func TestLaColaPreguntaPorSuPool(t *testing.T) {
	base := dbtest.Pool(t)
	paginas, dePaginas := dbtest.Contado(t, base)
	cola, deCola := dbtest.Contado(t, base)
	rc, err := New(paginas, store.New(paginas), nil, WithQueuePool(cola))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := rc.Start(ctx); err != nil {
		t.Fatal(err)
	}
	pedidas := 0
	for ctx.Err() == nil && pedidas < 2*len(QueueLimits(1)) {
		pedidas += len(deCola.Tomar("JobGetAvailable"))
		time.Sleep(20 * time.Millisecond)
	}
	if err := rc.Stop(context.WithoutCancel(ctx)); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != nil {
		t.Fatal("la cola no preguntó por su pool")
	}
	if q := dePaginas.Tomar("river_queue"); len(q) != 0 {
		t.Fatalf("River preguntó %d veces por el pool de las páginas: %q", len(q), q[0])
	}
}
