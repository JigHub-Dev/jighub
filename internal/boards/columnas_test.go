package boards_test

import (
	"context"
	"errors"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/boards"
)

func TestColumnCreateAndLimits(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	st := e.status(t, e.load(t))
	doing, done := st.Options[1], st.Options[2]

	// El issue y el borrador nacen en la columna, por encima de la regla «al añadir».
	col := boards.Column{FieldID: st.ID, Value: doing.ID.String()}
	iss, err := e.svc.OpenIssueIn(ctx, e.board, col, e.cp, "Desde la columna", e.actor)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddDraftIn(ctx, e.board, boards.Column{FieldID: st.ID}, "Sin valor", e.actor); err != nil {
		t.Fatal(err)
	}
	d := e.load(t)
	got := map[string]string{}
	for _, it := range d.Items {
		got[it.Title] = optName(e.status(t, d), it)
	}
	if got["Desde la columna"] != doing.Name || got["Sin valor"] != "" || iss.Number != 1 {
		t.Fatalf("columnas: %v #%d", got, iss.Number)
	}

	// Con una columna que no existe no se abre nada ni se gasta número.
	bad := boards.Column{FieldID: st.ID, Value: uuid.NewString()}
	if _, err := e.svc.OpenIssueIn(ctx, e.board, bad, e.cp, "No entra", e.actor); !errors.Is(err, boards.ErrOption) {
		t.Fatalf("columna inventada: %v", err)
	}
	if next := e.issue(t, e.cp, "La siguiente"); next.Number != 2 {
		t.Fatalf("se gastó un número: #%d", next.Number)
	}

	// Límites: se ponen y se quitan; no impiden seguir añadiendo.
	if err := e.svc.SetLimits(ctx, e.board, st.ID, map[uuid.UUID]int{doing.ID: 1, done.ID: 5}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.AddDraftIn(ctx, e.board, col, "Por encima del límite", e.actor); err != nil {
		t.Fatalf("el límite no bloquea: %v", err)
	}
	f := e.status(t, e.load(t))
	if f.Options[1].Limit != 1 || f.Options[2].Limit != 5 || f.Options[0].Limit != 0 {
		t.Fatalf("límites: %+v", f.Options)
	}
	if err := e.svc.SetLimits(ctx, e.board, st.ID, map[uuid.UUID]int{doing.ID: 0}); err != nil {
		t.Fatal(err)
	}
	if f = e.status(t, e.load(t)); f.Options[1].Limit != 0 || f.Options[2].Limit != 5 {
		t.Fatalf("quitar uno no toca los demás: %+v", f.Options)
	}
	for _, n := range []int{-1, 1000} {
		if err := e.svc.SetLimits(ctx, e.board, st.ID, map[uuid.UUID]int{doing.ID: n}); !errors.Is(err, boards.ErrLimit) {
			t.Fatalf("límite %d: %v", n, err)
		}
	}
	if err := e.svc.SetLimits(ctx, e.board, st.ID, map[uuid.UUID]int{uuid.New(): 2}); !errors.Is(err, boards.ErrOption) {
		t.Fatalf("columna de otro: %v", err)
	}

	// Un tablero cerrado no cambia.
	closed, err := e.svc.SetClosed(ctx, e.board, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.OpenIssueIn(ctx, closed, col, e.cp, "Tarde", e.actor); !errors.Is(err, boards.ErrClosed) {
		t.Fatalf("cerrado: %v", err)
	}
	if err := e.svc.SetLimits(ctx, closed, st.ID, map[uuid.UUID]int{doing.ID: 2}); !errors.Is(err, boards.ErrClosed) {
		t.Fatalf("límites en cerrado: %v", err)
	}
}
