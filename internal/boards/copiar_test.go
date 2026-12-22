package boards_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
)

func TestCopyBoard(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.issue(t, e.cp, "Se lee")
	e.issue(t, e.cp2, "No se lee")
	e.add(t, e.p1, 1)
	e.add(t, e.p2, 1)
	draft, err := e.svc.AddDraft(ctx, e.board, "Idea", "Unas líneas", e.actor)
	if err != nil {
		t.Fatal(err)
	}
	status := e.status(t, e.load(t))
	doing := status.Options[1].ID
	if err := e.svc.SetLimits(ctx, e.board, status.ID, map[uuid.UUID]int{doing: 3}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetValue(ctx, e.board, draft, status.ID, "En curso", "ana"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddView(ctx, e.board, "Por estado", boards.LayoutTable, boards.ViewConfig{Group: status.ID.String(), Columns: []string{boards.ColTitle, status.ID.String()}}); err != nil {
		t.Fatal(err)
	}

	load := func(b boards.Board) *boards.Data {
		d, err := e.svc.Load(ctx, b, nil)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	// Sin pedir nada va solo la forma; es privada aunque el original no lo sea.
	empty, n, err := e.svc.Copy(ctx, e.board, e.actor, boards.CopyOptions{})
	if err != nil || n != 0 || empty.Title != "Copia de Camino a v1" || empty.Visibility != authz.VisPrivate || empty.OrgID != e.org.ID || empty.Number == e.board.Number {
		t.Fatalf("copia = %+v %d %v", empty, n, err)
	}
	d := load(empty)
	f := e.status(t, d)
	if len(d.Items) != 0 || f.ID == status.ID || len(f.Options) != 3 || f.Options[1].Limit != 3 || len(d.Rules) != 3 || len(d.Views) != 3 {
		t.Fatalf("forma = %+v", d)
	}
	for _, r := range d.Rules {
		if r.FieldID != f.ID {
			t.Fatalf("regla sin reapuntar: %+v", r)
		}
	}
	for _, v := range d.Views {
		if strings.Contains(string(v.Config.JSON()), status.ID.String()) {
			t.Fatalf("vista que apunta al original: %s", v.Config.JSON())
		}
	}

	// Con borradores e issues: solo los de proyectos legibles, con sus valores.
	full, n, err := e.svc.Copy(ctx, e.board, e.actor, boards.CopyOptions{
		Title: "Plantilla", Drafts: true, Issues: true, Readable: func(id uuid.UUID) bool { return id == e.p1.ID },
	})
	if err != nil || n != 2 {
		t.Fatalf("copia llena: %d %v", n, err)
	}
	d = load(full)
	f = e.status(t, d)
	if len(d.Items) != 2 || d.Hidden != 0 || d.Items[0].ProjectID != e.p1.ID || !d.Items[1].Draft || optName(f, d.Items[1]) != "En curso" {
		t.Fatalf("tarjetas = %+v (ocultas %d)", d.Items, d.Hidden)
	}
	// Sin saber qué puede leer, no va ningún issue.
	if _, n, err = e.svc.Copy(ctx, e.board, e.actor, boards.CopyOptions{Issues: true}); err != nil || n != 0 {
		t.Fatalf("sin lector: %d %v", n, err)
	}
	// El original no cambia.
	if got := e.load(t); len(got.Items) != 3 || len(got.Views) != 3 {
		t.Fatalf("original = %d tarjetas, %d vistas", len(got.Items), len(got.Views))
	}
}
