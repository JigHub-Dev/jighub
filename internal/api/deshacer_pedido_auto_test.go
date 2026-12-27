package api_test

import (
	"context"
	"strconv"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/jigd"
	"jighub/internal/revert"
)

// El pedido que nace solo de una conversación se deshace entero con su primer @N, y lo de otro agente se queda.
func TestUndoAutoRequest(t *testing.T) {
	e := setupUndo(t)
	land := func(agent, path string) {
		e.jd.Call("land", map[string]any{"project": "cerrado", "files": []any{map[string]any{"path": path, "content": "x\n"}},
			"motive": "añade " + path, "task": "la conversación de " + agent, "agent": agent})
	}
	land("luis", "uno.txt")
	land("luis", "dos.txt")
	land("eva", "tres.txt")
	refreshIndex(t, e)

	ctx := context.Background()
	got, err := e.issues().AutoRequests(ctx, e.cp, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	var first uint64
	for _, q := range got.Requests {
		if len(q.Changes) == 2 {
			first = q.ID
		}
	}
	if first == 0 {
		t.Fatalf("no salió el pedido de dos cambios: %+v", got.Requests)
	}
	svc := revert.Service{JD: jigd.New(e.jd.Socket), Q: e.q}
	src := revert.Source{Kind: revert.SourceAuto, Ref: strconv.FormatUint(first, 10), Issues: e.issues(), Project: e.cp}
	v, err := svc.Survey(ctx, e.priv, e.ana, src, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.Batch.Ready() != 2 || v.Why[first] != revert.WhyAuto {
		t.Fatalf("ensayo: %d listos, %v", v.Batch.Ready(), v.Why)
	}
	ran, err := svc.Run(ctx, e.priv, e.ana, v, revert.RunInput{Confirm: true, Seen: v.Seen(), Motive: "fuera"})
	if err != nil {
		t.Fatal(err)
	}
	if ran.Undo.Row.State != "done" {
		t.Fatalf("quedó %q: %s", ran.Undo.Row.State, ran.Undo.Row.StoppedWhy)
	}
	if e.read(t, "uno.txt") != "(no está)" || e.read(t, "dos.txt") != "(no está)" || e.read(t, "tres.txt") != "x\n" {
		t.Error("no se quitó justo lo de esa conversación")
	}
}
