package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/issues"
	"jighub/internal/jigd"
)

// where encola n issues y le pone a cada uno su carpeta; "" es ninguna.
func (e env) where(t *testing.T, folders ...string) {
	t.Helper()
	e.queued(t, len(folders))
	for k, f := range folders {
		if f != "" {
			e.asks(t, k+1, issues.QueueWants{Folders: []string{f}})
		}
	}
}

func TestQueueLeavesForLaterWhatShares(t *testing.T) {
	e := setup(t)
	e.where(t, "internal/web", "internal/web/static", "docs", "")
	if out := e.take(t, "uno"); out == nil || out.Issue.Number != 1 || len(out.Clashes) != 0 {
		t.Fatalf("el primero: %+v", out)
	}
	// El #2 cae dentro de lo de «uno»: sale antes lo demás, también lo que no dice carpetas.
	for _, want := range []int{3, 4} {
		if out := e.take(t, "dos"); out == nil || out.Issue.Number != want || len(out.Clashes) != 0 {
			t.Fatalf("esperaba #%d: %+v", want, out)
		}
	}
	// Solo queda lo que choca: de fábrica se reparte diciendo quién está.
	out := e.take(t, "tres")
	if out == nil || out.Issue.Number != 2 || len(out.Clashes) != 1 || out.Clashes[0].Agent != "uno" || out.Clashes[0].Number != 1 {
		t.Fatalf("solo lo que choca: %+v", out)
	}
	if text := issues.ClashText(out.Clashes); !strings.Contains(text, "uno tiene #1 en internal/web/static") {
		t.Fatalf("el encargo lo dice: %q", text)
	}
}

func TestQueueWaitsOnClashButNotForever(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	start := time.Now()
	later := time.Duration(0)
	e.svc.Now = func() time.Time { return start.Add(later) }
	limits := issues.DefaultQueueLimits()
	limits.WaitOnClash = true
	if err := e.svc.SetQueueLimits(ctx, e.cp, limits); err != nil {
		t.Fatal(err)
	}
	e.where(t, "docs", "docs")
	uno, dos := e.taker(t, "uno"), e.taker(t, "dos")
	if out := e.takeWith(t, uno); out == nil || out.Issue.Number != 1 {
		t.Fatalf("el primero: %+v", out)
	}
	if out := e.takeWith(t, dos); out != nil {
		t.Fatalf("debía esperar: #%d", out.Issue.Number)
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 2 {
		t.Fatalf("cola: %+v %v", items, err)
	}
	held := items[1]
	if !held.Hold || !strings.Contains(held.Waiting(), "espera por choque: uno tiene #1 en docs") {
		t.Fatalf("la cola dice por quién: %q", held.Waiting())
	}
	if held.TakeableBy(dos) || !held.HeldByClash(dos) || !held.TakeableBy(uno) {
		t.Fatal("lo propio no estorba y lo ajeno sí")
	}
	// Renovar sin fin no retiene: pasado un plazo desde que se vio, sale avisando.
	later = 90 * time.Minute
	if _, err := e.svc.RenewTaken(ctx, e.cp, 1, uno); err != nil {
		t.Fatal(err)
	}
	if out := e.takeWith(t, dos); out != nil {
		t.Fatalf("aún en plazo: #%d", out.Issue.Number)
	}
	later = 150 * time.Minute
	out := e.takeWith(t, dos)
	if out == nil || out.Issue.Number != 2 || len(out.Clashes) != 1 {
		t.Fatalf("pasado el plazo: %+v", out)
	}
}

func TestQueueSeesDraftsAndIntents(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	folder := func(agent, state, path string, silent bool) jigd.Folder {
		return jigd.Folder{Agent: &agent, State: state, Paths: []string{path}, Presence: jigd.Presence{Expired: silent}}
	}
	e.svc.JigFolders = func(context.Context, uuid.UUID) ([]jigd.Folder, error) {
		return []jigd.Folder{
			folder("otro", "busy", "internal/api/cola.go", false),
			folder("libre", "free", "docs/a.md", false),
			folder("mudo", "busy", "docs/b.md", true),
			folder("uno", "busy", "docs/c.md", false),
		}, nil
	}
	now := time.Now()
	for _, x := range []struct {
		path string
		at   time.Time
	}{{"cmd", now}, {"docs", now.Add(-5 * time.Hour)}} { // el viejo, renovado, ya no cuenta para la cola
		if _, err := autoria.DeclareIntent(ctx, e.pool, e.proj.ID, e.ana.ID, autoria.Intent{Agent: "avisa", Path: x.path}, 6*time.Hour, x.at); err != nil {
			t.Fatal(err)
		}
	}
	e.where(t, "internal/api", "docs", "cmd")
	// Ni la carpeta libre, ni la muda, ni lo propio, ni el aviso viejo estorban al #2.
	if out := e.take(t, "uno"); out == nil || out.Issue.Number != 2 || len(out.Clashes) != 0 {
		t.Fatalf("lo que no choca: %+v", out)
	}
	out := e.take(t, "uno")
	if out == nil || out.Issue.Number != 1 || len(out.Clashes) != 1 || out.Clashes[0].Via != issues.ClashDraft || out.Clashes[0].Agent != "otro" {
		t.Fatalf("cambios sin entrar: %+v", out)
	}
	out = e.take(t, "dos")
	if out == nil || out.Issue.Number != 3 || len(out.Clashes) != 1 || out.Clashes[0].Via != issues.ClashIntent || out.Clashes[0].Agent != "avisa" {
		t.Fatalf("aviso de intención: %+v", out)
	}
}

func TestQueueGivesWhenJigDoesNotAnswer(t *testing.T) {
	e := setup(t)
	e.svc.JigFolders = func(context.Context, uuid.UUID) ([]jigd.Folder, error) { return nil, errors.New("jig caído") }
	e.where(t, "docs")
	if out := e.take(t, "uno"); out == nil || out.Issue.Number != 1 {
		t.Fatalf("sin jig se reparte: %+v", out)
	}
}
