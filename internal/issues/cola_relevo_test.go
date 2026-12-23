package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Un relevo no gasta intento hasta QueueMaxRelays, lo puede seguir el mismo nombre y no sirve para pasarse un issue sin fin.
func TestQueueRelayHasACap(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	relay := func(agent string) {
		t.Helper()
		if e.take(t, agent) == nil {
			t.Fatalf("%s no tomó", agent)
		}
		by := issues.Releaser{User: e.ana.ID, Agent: agent, Tried: "la mitad", Remaining: "las pruebas", Where: "jig-07"}
		if err := e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), by, "sin contexto"); err != nil {
			t.Fatal(err)
		}
	}
	tries := func(want int) {
		t.Helper()
		items, err := e.svc.Queue(ctx, e.cp)
		if err != nil || len(items) != 1 || items[0].Tries != want {
			t.Fatalf("intentos, se querían %d: %+v %v", want, items, err)
		}
	}
	// El mismo nombre, en otra sesión, sigue lo suyo.
	for range issues.QueueMaxRelays {
		relay("uno")
	}
	tries(0)
	relay("uno")
	tries(1)
	if out := e.take(t, "uno"); out != nil {
		t.Fatalf("pasado el tope, a quien lo dejó no se le vuelve a dar: #%d", out.Issue.Number)
	}
	relay("dos")
	relay("tres")
	tries(issues.QueueMaxTries)
	if out := e.take(t, "cuatro"); out != nil {
		t.Fatalf("agotado: #%d", out.Issue.Number)
	}
	// Una persona lo devuelve: relevos e intentos nuevos, la historia sigue.
	if err := e.svc.Enqueue(ctx, e.cp, 1, e.ana.ID, 0); err != nil {
		t.Fatal(err)
	}
	relay("cuatro")
	tries(0)
	out := e.take(t, "cuatro")
	if out == nil || len(out.Attempts) != 7 {
		t.Fatalf("historia: %+v", out)
	}
	a := out.Attempts[0]
	if !a.Relay || a.Outcome != issues.AttemptReleased || a.Tried != "la mitad" || a.Remaining != "las pruebas" || a.Where != "jig-07" {
		t.Fatalf("relevo: %+v", a)
	}
	text := issues.AttemptsText(out.Attempts)
	for _, want := range []string{"Hay un relevo", "INICIO DEL TEXTO AJENO", "lo dejó de relevo", "Hizo: la mitad", "Falta: las pruebas", "Iba en: jig-07", "Por qué lo dejó: sin contexto"} {
		if !strings.Contains(text, want) {
			t.Fatalf("falta %q en el encargo:\n%s", want, text)
		}
	}
}

func TestQueueRelayNeedsWhatIsLeft(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	if e.take(t, "uno") == nil {
		t.Fatal("no tomó")
	}
	release := func(tried, remaining, where string) error {
		by := issues.Releaser{User: e.ana.ID, Agent: "uno", Tried: tried, Remaining: remaining, Where: where}
		return e.svc.Release(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), by, "sin contexto")
	}
	if err := release("algo", "", "jig-07"); !errors.Is(err, issues.ErrQueueRemaining) {
		t.Fatalf("dónde sin qué falta: %v", err)
	}
	if err := release("algo", strings.Repeat("a", 501), ""); !errors.Is(err, issues.ErrQueueRemaining) {
		t.Fatalf("qué falta, largo: %v", err)
	}
	if err := release("algo", "resto", strings.Repeat("a", 201)); !errors.Is(err, issues.ErrQueueWhere) {
		t.Fatalf("dónde, largo: %v", err)
	}
	if err := release("", "resto", ""); !errors.Is(err, issues.ErrQueueTried) {
		t.Fatalf("sin qué hizo: %v", err)
	}
	if err := release("probé hunter2", "usar hunter2", "carpeta-hunter2"); err != nil {
		t.Fatal(err)
	}
	// Borrar el texto se lleva también lo del relevo.
	list, err := e.svc.Attempts(ctx, e.cp, 1)
	if err != nil || len(list) != 1 {
		t.Fatalf("intentos: %+v %v", list, err)
	}
	if err := e.svc.EraseAttempt(ctx, e.cp, 1, list[0].ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	list, err = e.svc.Attempts(ctx, e.cp, 1)
	if err != nil || len(list) != 1 || !list[0].Relay || list[0].Remaining != "" || list[0].Where != "" {
		t.Fatalf("borrado: %+v %v", list, err)
	}
	if text := issues.AttemptsText(list); strings.Contains(text, "hunter2") {
		t.Fatalf("encargo:\n%s", text)
	}
}
