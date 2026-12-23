package boards_test

import (
	"context"
	"testing"

	"jighub/internal/boards"
)

// «Al proponer» es una regla más: sin ella no pasa nada y con ella el ítem cambia de opción.
func TestReglaAlProponer(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	i := e.issue(t, e.cp, "Subasta no cierra")
	e.add(t, e.p1, i.Number)
	f := e.status(t, e.load(t))
	if err := e.svc.OnIssueProposed(ctx, e.p1.ID, i.Number); err != nil {
		t.Fatal(err)
	}
	if d := e.load(t); optName(f, d.Items[0]) != "Por hacer" {
		t.Fatalf("sin regla: %q", optName(f, d.Items[0]))
	}
	if err := e.svc.SetRule(ctx, e.board, boards.TriggerProposed, f.ID, f.Options[1].ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.OnIssueProposed(ctx, e.p1.ID, i.Number); err != nil {
		t.Fatal(err)
	}
	if d := e.load(t); optName(f, d.Items[0]) != "En curso" {
		t.Fatalf("con regla: %q", optName(f, d.Items[0]))
	}
}
