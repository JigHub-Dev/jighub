package checks_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/checks"
	"jighub/internal/dbtest"
	"jighub/internal/espacio"
	"jighub/internal/jigd"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// sinMedida es un jig que no ocupa nada.
type sinMedida struct{}

func (sinMedida) Usage(context.Context, string) (jigd.ProjectUsage, error) {
	return jigd.ProjectUsage{}, nil
}
func (sinMedida) SetProjectQuota(context.Context, string, int64) error { return nil }

func conTronco(t *testing.T) (*pgxpool.Pool, *checks.Service, store.Project, checks.Actor) {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "web", Name: "Web", JigdProject: "web", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "a", Motive: "m", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	return pool, checks.New(pool, q), p, checks.Actor{Kind: "user", Name: "ci"}
}

func cuenta(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) (n int64) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

const (
	filasHistorial = "SELECT count(*) FROM change_check_history WHERE check_id = $1"
	bytesDe        = "SELECT bytes FROM change_checks WHERE id = $1"
)

// Un token de CI que alterna el resumen miles de veces: el historial no pasa del tope, lo que ocupa tampoco, y el estado vigente
// (y el de otro check) es el último reportado.
func TestMilesDeReportesNoCrecen(t *testing.T) {
	ctx := context.Background()
	pool, svc, p, ci := conTronco(t)
	otro, _, err := svc.Report(ctx, p, 1, ci, checks.Input{Name: "lint", State: "success"})
	if err != nil {
		t.Fatal(err)
	}
	var c checks.Check
	var tope int64
	for i := range 3000 {
		state := "success"
		if i%2 == 0 {
			state = "failure"
		}
		if c, _, err = svc.Report(ctx, p, 1, ci, checks.Input{Name: "build", State: state, Summary: fmt.Sprintf("intento %05d", i)}); err != nil {
			t.Fatal(err)
		}
		if i == 100 {
			tope = cuenta(t, pool, bytesDe, c.ID)
		}
	}
	if n := cuenta(t, pool, filasHistorial, c.ID); n != checks.MaxHistory {
		t.Fatalf("filas: %d", n)
	}
	if n := cuenta(t, pool, bytesDe, c.ID); n != tope || n == 0 {
		t.Fatalf("bytes: %d, a los 100 reportes %d", n, tope)
	}
	h, err := svc.History(ctx, c, nil, 100)
	if err != nil || len(h) != checks.MaxHistory || h[0].Summary != "intento 02979" || h[len(h)-1].Summary != "intento 02999" {
		t.Fatalf("historial: %d %v %v", len(h), h, err)
	}
	// De a páginas, sin repetir ni saltar; un cursor de un reporte ya recortado se rechaza.
	page, err := svc.History(ctx, c, nil, 5)
	if err != nil || len(page) != 5 {
		t.Fatalf("página: %v %v", page, err)
	}
	next, err := svc.History(ctx, c, &page[4].ID, 5)
	if err != nil || len(next) != 5 || next[0].ID != h[5].ID {
		t.Fatalf("segunda página: %v %v", next, err)
	}
	for i := range 6 {
		if _, _, err := svc.Report(ctx, p, 1, ci, checks.Input{Name: "build", State: "pending", Summary: fmt.Sprint(i)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.History(ctx, c, &page[4].ID, 5); !errors.Is(err, checks.ErrCursor) {
		t.Fatalf("cursor recortado: %v", err)
	}
	if got, err := svc.Get(ctx, p.ID, 1, "lint", checks.Anyone); err != nil || got.State != "success" || got.UpdatedAt != otro.UpdatedAt {
		t.Fatalf("otro check: %+v %v", got, err)
	}
	if got, err := svc.Get(ctx, p.ID, 1, "build", checks.Anyone); err != nil || got.State != "pending" || got.Summary != "5" {
		t.Fatalf("vigente: %+v %v", got, err)
	}
}

// Nombres sin fin, a la vez: entran MaxPerTx exactos. Cambios que no existen: ninguno. Textos que no caben: ninguno.
func TestNombresInfinitosYBasura(t *testing.T) {
	ctx := context.Background()
	pool, svc, p, ci := conTronco(t)
	var wg sync.WaitGroup
	var mu sync.Mutex
	entraron, rechazados := 0, 0
	for i := range checks.MaxPerTx * 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := svc.Report(ctx, p, 1, ci, checks.Input{Name: fmt.Sprintf("job-%d", i), State: "success"})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				entraron++
			case errors.Is(err, checks.ErrLimit):
				rechazados++
			default:
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if entraron != checks.MaxPerTx || rechazados != checks.MaxPerTx*3 {
		t.Fatalf("entraron %d, rechazados %d", entraron, rechazados)
	}
	for _, tx := range []uint64{0, 2, 1 << 40, math.MaxInt64, 1 << 63, math.MaxUint64} {
		if _, _, err := svc.Report(ctx, p, tx, ci, checks.Input{Name: "x", State: "success"}); !errors.Is(err, checks.ErrNoLand) {
			t.Errorf("@%d: %v", tx, err)
		}
	}
	for _, in := range []checks.Input{
		{Name: "x", State: "success", Summary: strings.Repeat("a", 1<<20)},
		{Name: strings.Repeat("a", 1<<20), State: "success"},
		{Name: "x", State: "success", URL: "https://ci.example.com/" + strings.Repeat("a", 1<<20)},
		{Name: "x", State: "success", Summary: "a\x00b"},
	} {
		if _, _, err := svc.Report(ctx, p, 1, ci, in); !checks.IsUserError(err) {
			t.Errorf("debía ser error de validación: %v", err)
		}
	}
	for _, name := range []string{"a\x00b", "\xff", strings.Repeat("a", 1<<20)} {
		if _, err := svc.Get(ctx, p.ID, 1, name, checks.Anyone); !errors.Is(err, checks.ErrNoCheck) {
			t.Errorf("nombre imposible: %v", err)
		}
	}
	if n := cuenta(t, pool, "SELECT count(*) FROM change_checks"); n != checks.MaxPerTx {
		t.Fatalf("checks: %d", n)
	}
}

// Lo guardado antes del tope (bytes = 0) se recorta por lotes y queda contado, sin tocar el estado vigente.
func TestSweepRecortaLoAntiguo(t *testing.T) {
	ctx := context.Background()
	pool, svc, p, ci := conTronco(t)
	sql := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// 130 checks viejos (más de un lote); tres con 2500 reportes cada uno (más que una transacción).
	sql(`INSERT INTO change_checks (project_id, tx, name, state, summary, reported_by_kind, reported_by_name)
	     SELECT $1, 1 + n / 50, 'viejo-' || n, 'failure', 'vigente', 'user', 'ci' FROM generate_series(1, 130) n`, p.ID)
	sql(`INSERT INTO change_check_history (check_id, state, summary, reported_by_name, reported_at)
	     SELECT c.id, 'success', 'paso ' || n, 'ci', now() - interval '1 day' + n * interval '1 second'
	     FROM change_checks c, generate_series(1, 2500) n WHERE c.name IN ('viejo-1', 'viejo-60', 'viejo-130')`)
	// Un reporte sobre uno sin limpiar recorta de paso, pero no lo da por contado.
	c, _, err := svc.Report(ctx, p, 1, ci, checks.Input{Name: "viejo-1", State: "error", Summary: "nuevo"})
	if err != nil {
		t.Fatal(err)
	}
	if n := cuenta(t, pool, filasHistorial, c.ID); n != 2501-100 || cuenta(t, pool, bytesDe, c.ID) != 0 {
		t.Fatalf("tras un reporte: %d filas", n)
	}
	if h, err := svc.History(ctx, c, nil, 1000); err != nil || len(h) != checks.MaxHistory || h[len(h)-1].Summary != "nuevo" {
		t.Fatalf("historial sin limpiar: %d %v", len(h), err)
	}
	borradas, err := svc.Sweep(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := int64(2501 - 100 - checks.MaxHistory + 2*(2500-checks.MaxHistory)); borradas != want {
		t.Fatalf("borradas %d, esperaba %d", borradas, want)
	}
	if n := cuenta(t, pool, "SELECT count(*) FROM change_checks WHERE bytes = 0"); n != 0 {
		t.Fatalf("sin contar: %d", n)
	}
	if n := cuenta(t, pool, "SELECT max(n) FROM (SELECT count(*) AS n FROM change_check_history GROUP BY check_id) x"); n != checks.MaxHistory {
		t.Fatalf("máximo por check: %d", n)
	}
	if n := cuenta(t, pool, "SELECT count(*) FROM change_checks WHERE state = 'failure' AND summary = 'vigente'"); n != 129 {
		t.Fatalf("vigentes intactos: %d", n)
	}
	if got, err := svc.Get(ctx, p.ID, 1, "viejo-1", checks.Anyone); err != nil || got.State != "error" || got.Summary != "nuevo" {
		t.Fatalf("vigente: %+v %v", got, err)
	}
	if n := cuenta(t, pool, "SELECT count(*) FROM change_check_history WHERE summary = 'paso 2500'"); n != 3 {
		t.Fatalf("se conservan los más nuevos: %d", n)
	}
	if n, err := svc.Sweep(ctx); n != 0 || err != nil {
		t.Fatalf("segunda pasada: %d %v", n, err)
	}
}

// Lo de los checks cuenta en el espacio: sin sitio no entra nada nuevo, y repetir lo mismo sigue sin ser un error.
func TestCuentaEnElEspacio(t *testing.T) {
	ctx := context.Background()
	pool, svc, p, ci := conTronco(t)
	qs := quota.New(pool, false)
	qs.StorageBaseMB = 1
	space := espacio.New(pool, sinMedida{}, qs)
	svc.Room = space.Fits
	in := checks.Input{Name: "build", State: "success", Summary: "bien"}
	c, _, err := svc.Report(ctx, p, 1, ci, in)
	if err != nil {
		t.Fatal(err)
	}
	usado := cuenta(t, pool, bytesDe, c.ID)
	if got, err := qs.StorageUsed(ctx, p.OrgID); err != nil || got != usado || usado < 256 {
		t.Fatalf("usado %d, en el check %d: %v", got, usado, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE change_checks SET bytes = $1", 1<<20); err != nil {
		t.Fatal(err)
	}
	var full *quota.Exceeded
	if _, _, err := svc.Report(ctx, p, 1, ci, checks.Input{Name: "otro", State: "success"}); !errors.As(err, &full) {
		t.Fatalf("sin sitio: %v", err)
	}
	if n := cuenta(t, pool, "SELECT count(*) FROM change_checks"); n != 1 {
		t.Fatalf("no debía escribir: %d", n)
	}
	if _, changed, err := svc.Report(ctx, p, 1, ci, in); err != nil || changed {
		t.Fatalf("lo mismo: %v %v", changed, err)
	}
}

// Sin espacio el verde anterior no se queda a la vista: el estado se guarda pelado; lo que no cambia nada visible se rechaza.
func TestSinEspacioElFalloSeGuarda(t *testing.T) {
	ctx := context.Background()
	pool, svc, p, ci := conTronco(t)
	in := func(name, state, summary string) checks.Input {
		return checks.Input{Name: name, State: state, Summary: summary, URL: "https://ci.example.com/1"}
	}
	if _, _, err := svc.Report(ctx, p, 1, ci, in("build", "success", "verde")); err != nil {
		t.Fatal(err)
	}
	svc.Room = func(context.Context, uuid.UUID, int64) error {
		return &quota.Exceeded{Resource: quota.StorageMB, Limit: 1, Used: 1, Add: 1}
	}
	var full *quota.Exceeded
	for _, bad := range []checks.Input{in("build", "success", "otro resumen"), in("nuevo", "success", ""), in("nuevo", "pending", "")} {
		if _, _, err := svc.Report(ctx, p, 1, ci, bad); !errors.As(err, &full) {
			t.Fatalf("%+v: %v", bad, err)
		}
	}
	for _, red := range []checks.Input{in("build", "failure", "rompió"), in("nuevo", "error", "rompió")} {
		c, changed, err := svc.Report(ctx, p, 1, ci, red)
		if err != nil || !changed || c.State != red.State || c.Summary != "" || c.URL != "" {
			t.Fatalf("%s: %+v %v %v", red.Name, c, changed, err)
		}
		if _, changed, err = svc.Report(ctx, p, 1, ci, red); err != nil || changed {
			t.Fatalf("reintento de %s: %v %v", red.Name, changed, err)
		}
	}
	if got, err := svc.Get(ctx, p.ID, 1, "build", checks.Anyone); err != nil || got.State != "failure" {
		t.Fatalf("vigente: %+v %v", got, err)
	}
	if n := cuenta(t, pool, "SELECT count(*) FROM change_check_history"); n != 3 {
		t.Fatalf("historial: %d", n)
	}
}

// Alternar el resumen no crea un aviso por reporte; un cambio de estado avisa aunque el tope esté gastado.
func TestAvisosPorHora(t *testing.T) {
	ctx := context.Background()
	pool, svc, p, ci := conTronco(t)
	var avisos []string
	svc.OnReport = func(_ context.Context, _ store.Project, c checks.Check) { avisos = append(avisos, c.State) }
	report := func(state, summary string) {
		t.Helper()
		if _, changed, err := svc.Report(ctx, p, 1, ci, checks.Input{Name: "build", State: state, Summary: summary}); err != nil || !changed {
			t.Fatal(changed, err)
		}
	}
	for i := range 200 {
		report("pending", fmt.Sprint(i%2))
	}
	if len(avisos) != checks.MaxNoticesPerHour {
		t.Fatalf("avisos: %d", len(avisos))
	}
	report("failure", "")
	report("success", "")
	report("success", "solo el resumen")
	if len(avisos) != checks.MaxNoticesPerHour+2 || avisos[len(avisos)-1] != "success" {
		t.Fatalf("cambios de estado: %v", avisos[checks.MaxNoticesPerHour:])
	}
	if _, err := pool.Exec(ctx, "UPDATE change_checks SET notices_since = now() - interval '2 hours'"); err != nil {
		t.Fatal(err)
	}
	report("success", "a la hora siguiente")
	if len(avisos) != checks.MaxNoticesPerHour+3 {
		t.Fatalf("la hora nueva: %d", len(avisos))
	}
}
