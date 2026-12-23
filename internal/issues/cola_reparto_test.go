package issues_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

// asks vuelve a poner un issue diciendo a quién le toca.
func (e env) asks(t *testing.T, number int, wants issues.QueueWants) {
	t.Helper()
	if err := e.svc.EnqueueAsking(context.Background(), e.cp, number, e.ana.ID, 0, wants); err != nil {
		t.Fatal(err)
	}
}

func (e env) takeWith(t *testing.T, tk issues.Taker) *issues.Taken {
	t.Helper()
	out, err := e.svc.Take(context.Background(), e.cp, tk)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestQueueGivesBySizeLevelAndFolders(t *testing.T) {
	e := setup(t)
	e.queued(t, 3)
	large, high := 3, 3
	e.asks(t, 1, issues.QueueWants{Size: &large, Level: &high})
	e.asks(t, 2, issues.QueueWants{Folders: []string{"/internal/web/"}})

	// Sin declarar nada no toca lo que pide nivel; lo de carpetas, sí.
	if out := e.takeWith(t, e.taker(t, "uno")); out == nil || out.Issue.Number != 2 || !slices.Equal(out.Folders, []string{"internal/web"}) {
		t.Fatalf("sin declarar: %+v", out)
	}
	dos := e.taker(t, "dos")
	dos.Folders, dos.MaxSize, dos.Level = []string{"docs"}, 1, 2
	if out := e.takeWith(t, dos); out == nil || out.Issue.Number != 3 {
		t.Fatalf("barato: %+v", out)
	}
	tres := e.taker(t, "tres")
	tres.MaxSize, tres.Level = 2, 3
	if out := e.takeWith(t, tres); out != nil {
		t.Fatalf("es mayor que su talla: #%d", out.Issue.Number)
	}
	tres.MaxSize = 0
	if out := e.takeWith(t, tres); out == nil || out.Issue.Number != 1 || out.Size != 3 || out.Level != 3 {
		t.Fatalf("caro: %+v", out)
	}
}

func TestQueueAgentRulesBind(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 4)
	bug, err := e.svc.Labels().Create(ctx, e.cp, false, labels.Input{Name: "Bug", Color: "dc2626"})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, 3, 4} { // #2 no lleva la etiqueta
		if _, err := e.svc.Labels().Apply(ctx, issues.Subject(e.cp, n), bug.ID, conv.User(e.ana.ID, "ana")); err != nil {
			t.Fatal(err)
		}
	}
	e.asks(t, 2, issues.QueueWants{Folders: []string{"internal/web"}})
	e.asks(t, 3, issues.QueueWants{Folders: []string{"motor"}})
	e.asks(t, 4, issues.QueueWants{Folders: []string{"internal/api"}})
	rules, err := issues.ParseQueueRules("BUG", "internal")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetAgentQueueRules(ctx, e.bot.ID, e.ana.ID, rules); err != nil {
		t.Fatal(err)
	}
	// Ni declarando otra cosa ni mandando las reglas vacías sale de ellas: #1 no dice carpetas, #2 no lleva la etiqueta y #3 es de fuera.
	robot := e.taker(t, "robot")
	robot.Folders, robot.Rules = []string{"motor", "internal"}, issues.QueueRules{}
	if out := e.takeWith(t, robot); out == nil || out.Issue.Number != 4 {
		t.Fatalf("con reglas: %+v", out)
	}
	if out := e.takeWith(t, robot); out != nil {
		t.Fatalf("no hay más para él: #%d", out.Issue.Number)
	}
	// Un nombre sin cuenta no tiene reglas; y quitarlas devuelve todo.
	if out := e.takeWith(t, e.taker(t, "uno")); out == nil || out.Issue.Number != 1 {
		t.Fatalf("sin cuenta: %+v", out)
	}
	if err := e.svc.SetAgentQueueRules(ctx, e.bot.ID, e.ana.ID, issues.QueueRules{}); err != nil {
		t.Fatal(err)
	}
	if out := e.takeWith(t, e.taker(t, "robot")); out == nil || out.Issue.Number != 2 {
		t.Fatalf("sin reglas: %+v", out)
	}
}

func TestQueueSaysWhatNobodyCanTake(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	start := time.Now()
	now := start
	e.svc.Now = func() time.Time { return now }
	e.queued(t, 2)
	e.need(t, 1, 0, "rust")
	uno := e.taker(t, "uno")
	uno.Can = []string{"go"}
	if out := e.takeWith(t, uno); out == nil || out.Issue.Number != 2 {
		t.Fatalf("toma: %+v", out)
	}
	unmatched := func() []int {
		t.Helper()
		items, err := e.svc.Queue(ctx, e.cp)
		if err != nil {
			t.Fatal(err)
		}
		var out []int
		for _, i := range items {
			if i.Unmatched != "" {
				if i.Waiting() != i.Unmatched {
					t.Fatalf("la cola lo dice: %q", i.Waiting())
				}
				out = append(out, i.Number)
			}
		}
		return out
	}
	if got := unmatched(); len(got) != 0 {
		t.Fatalf("recién puesto no se dice: %v", got)
	}
	now = start.Add(90 * time.Minute)
	if got := unmatched(); !slices.Equal(got, []int{1}) {
		t.Fatalf("nadie de los que piden: %v", got)
	}
	only, err := issues.QueueUnmatched(ctx, e.q, nil, e.cp.ID, now)
	if err != nil || len(only) != 1 || only[0].Number != 1 {
		t.Fatalf("para «me toca revisar»: %+v %v", only, err)
	}
	// Con que uno de los que piden pueda, deja de decirse.
	dos := e.taker(t, "dos")
	dos.Can = []string{"rust"}
	dos, err = e.svc.Declared(ctx, dos)
	if err == nil {
		err = e.svc.QueueAsked(ctx, e.cp, dos)
	}
	if err != nil {
		t.Fatal(err)
	}
	if got := unmatched(); len(got) != 0 {
		t.Fatalf("ya hay quien: %v", got)
	}
	// Pasado un día sin que nadie pida, se dice de todo lo libre.
	now = start.Add(48 * time.Hour)
	if got := unmatched(); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("sin nadie: %v", got)
	}
}

func TestParseQueueFolders(t *testing.T) {
	got, err := issues.ParseFolders([]string{" ./docs/ ", "internal/web", "docs", ""}, 10)
	if err != nil || !slices.Equal(got, []string{"docs", "internal/web"}) {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"..", "a/../b", "/", "a//b", `a\b`} {
		if _, err := issues.ParseFolders([]string{bad}, 10); !errors.Is(err, issues.ErrQueueFolder) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, err := issues.ParseFolders([]string{"a", "b"}, 1); !errors.Is(err, issues.ErrQueueFolders) {
		t.Errorf("tope: %v", err)
	}
	if _, err := issues.ParseSize("enorme"); !errors.Is(err, issues.ErrQueueSize) {
		t.Errorf("talla: %v", err)
	}
}
