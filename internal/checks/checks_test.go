package checks_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/checks"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

func TestClean(t *testing.T) {
	long := strings.Repeat("a", 81)
	cases := []struct {
		name string
		in   checks.Input
		err  error
	}{
		{"ok", checks.Input{Name: " ci/build ", State: "success", Summary: " bien ", URL: "https://ci.example.com/run/1"}, nil},
		{"sin nombre", checks.Input{Name: "  ", State: "success"}, checks.ErrName},
		{"nombre largo", checks.Input{Name: long, State: "success"}, checks.ErrName},
		{"nombre con salto", checks.Input{Name: "a\nb", State: "success"}, checks.ErrName},
		{"nombre de 80", checks.Input{Name: strings.Repeat("ñ", 80), State: "pending"}, nil},
		{"estado raro", checks.Input{Name: "x", State: "ok"}, checks.ErrState},
		{"sin estado", checks.Input{Name: "x"}, checks.ErrState},
		{"resumen de 280", checks.Input{Name: "x", State: "error", Summary: strings.Repeat("é", 280)}, nil},
		{"resumen largo", checks.Input{Name: "x", State: "error", Summary: strings.Repeat("é", 281)}, checks.ErrSummary},
		{"url http", checks.Input{Name: "x", State: "failure", URL: "http://ci.example.com"}, checks.ErrURL},
		{"url con usuario", checks.Input{Name: "x", State: "failure", URL: "https://u:p@ci.example.com"}, checks.ErrURL},
		{"url sin sitio", checks.Input{Name: "x", State: "failure", URL: "https:///x"}, checks.ErrURL},
		{"url javascript", checks.Input{Name: "x", State: "failure", URL: "javascript:alert(1)"}, checks.ErrURL},
		{"url con espacio", checks.Input{Name: "x", State: "failure", URL: "https://ci.example.com/a b"}, checks.ErrURL},
		{"url larga", checks.Input{Name: "x", State: "failure", URL: "https://ci.example.com/" + strings.Repeat("a", 500)}, checks.ErrURL},
	}
	for _, c := range cases {
		out, err := checks.Clean(c.in)
		if err != c.err {
			t.Errorf("%s: error %v, esperaba %v", c.name, err, c.err)
		}
		if c.name == "ok" && (out.Name != "ci/build" || out.Summary != "bien") {
			t.Errorf("no se normalizó: %+v", out)
		}
	}
}

func TestReportUpsertHistoryYResumen(t *testing.T) {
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
	for i := 1; i <= 2; i++ {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: int64(i), Parent: int64(i - 1), Kind: "land", Agent: "a", Motive: "m", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	svc := checks.New(pool, q)
	var avisos []checks.Check
	svc.OnReport = func(_ context.Context, got store.Project, c checks.Check) {
		if got.ID != p.ID {
			t.Errorf("proyecto del aviso: %v", got.ID)
		}
		avisos = append(avisos, c)
	}
	u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "ci-bot", DisplayName: "CI", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	bot := checks.Actor{Kind: "agent", ID: &u.ID, Name: "ci-bot"}

	if _, _, err := svc.Report(ctx, p, 9, bot, checks.Input{Name: "build", State: "success"}); err != checks.ErrNoLand {
		t.Fatalf("un @N que no existe: %v", err)
	}
	c, changed, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "build", State: "pending", Summary: "compilando"})
	if err != nil || !changed || c.State != "pending" || c.Tx != 1 || c.ReportedBy.Name != "ci-bot" {
		t.Fatalf("crear: %+v %v %v", c, changed, err)
	}
	// Lo mismo otra vez: ni escribe ni avisa.
	if _, changed, err = svc.Report(ctx, p, 1, bot, checks.Input{Name: "build", State: "pending", Summary: "compilando"}); err != nil || changed {
		t.Fatalf("idéntico: %v %v", changed, err)
	}
	// Actualizar el mismo nombre: una sola fila, historial de dos.
	c2, changed, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "build", State: "failure", Summary: "rompió", URL: "https://ci.example.com/1"})
	if err != nil || !changed || c2.ID != c.ID || !c2.Failing() {
		t.Fatalf("actualizar: %+v %v %v", c2, changed, err)
	}
	if _, _, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "lint", State: "success"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "e2e", State: "error"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "docs", State: "pending"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Report(ctx, p, 2, bot, checks.Input{Name: "build", State: "success"}); err != nil {
		t.Fatal(err)
	}
	if len(avisos) != 6 { // los 6 reportes que cambiaron algo; el repetido no
		t.Fatalf("avisos: %d", len(avisos))
	}

	list, err := svc.List(ctx, p.ID, 1, checks.Anyone)
	if err != nil || len(list) != 4 || list[0].Name != "build" || list[0].State != "failure" || list[0].URL == "" {
		t.Fatalf("lista: %+v %v", list, err)
	}
	h, err := svc.History(ctx, list[0], nil, checks.MaxHistory)
	if err != nil || len(h) != 2 || h[0].State != "pending" || h[1].State != "failure" {
		t.Fatalf("historial: %+v %v", h, err)
	}
	sum, err := svc.Summaries(ctx, p.ID, []uint64{1, 2, 3}, checks.Anyone)
	if err != nil {
		t.Fatal(err)
	}
	if want := (checks.Summary{Total: 4, Success: 1, Failure: 2, Pending: 1}); sum[1] != want {
		t.Errorf("resumen de @1: %+v", sum[1])
	}
	if want := (checks.Summary{Total: 1, Success: 1}); sum[2] != want {
		t.Errorf("resumen de @2: %+v", sum[2])
	}
	if _, ok := sum[3]; ok {
		t.Error("un cambio sin checks no aparece")
	}

	// Tope por cambio: ya hay 4; con 46 más llega a 50 y el siguiente nombre se rechaza, pero uno existente se actualiza.
	for i := 0; i < checks.MaxPerTx-4; i++ {
		if _, _, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "job-" + strings.Repeat("x", i+1), State: "success"}); err != nil {
			t.Fatalf("job %d: %v", i, err)
		}
	}
	if _, _, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "uno-más", State: "success"}); err != checks.ErrLimit {
		t.Fatalf("tope: %v", err)
	}
	if _, _, err := svc.Report(ctx, p, 1, bot, checks.Input{Name: "build", State: "success"}); err != nil {
		t.Fatalf("actualizar con el cambio lleno: %v", err)
	}
}
