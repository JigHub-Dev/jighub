package boards_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/boards"
	"jighub/internal/store"
)

func TestMyViews(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	luis, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.svc.AddMyView(ctx, e.board, e.ana.ID, "  Mía  ", boards.LayoutTable, boards.ViewConfig{Filter: "is:open"})
	if err != nil || v.Name != "Mía" || !v.Personal {
		t.Fatalf("guardar: %+v %v", v, err)
	}
	if _, err := e.svc.AddMyView(ctx, e.board, e.ana.ID, "x", "otro", boards.ViewConfig{}); !errors.Is(err, boards.ErrLayout) {
		t.Fatalf("tipo: %v", err)
	}
	if _, err := e.svc.AddMyView(ctx, e.board, e.ana.ID, "x", boards.LayoutTable, boards.ViewConfig{Filter: strings.Repeat("a", 5000)}); !errors.Is(err, boards.ErrViewTooBig) {
		t.Fatalf("tamaño: %v", err)
	}
	if mine, err := e.svc.MyViews(ctx, e.board, luis.ID); err != nil || len(mine) != 0 {
		t.Fatalf("las de otra persona no salen: %v %v", mine, err)
	}
	if err := e.svc.DeleteMyView(ctx, e.board, luis.ID, v.ID); !errors.Is(err, boards.ErrView) {
		t.Fatalf("borrar la de otra: %v", err)
	}
	if err := e.svc.SetDefaultView(ctx, e.board, luis.ID, v.ID); !errors.Is(err, boards.ErrView) {
		t.Fatalf("elegir la de otra: %v", err)
	}

	// Por omisión: la propia; al borrarla se olvida.
	if err := e.svc.SetDefaultView(ctx, e.board, e.ana.ID, v.ID); err != nil {
		t.Fatal(err)
	}
	load := func() *boards.Data {
		d, err := e.svc.Load(ctx, e.board, func(uuid.UUID) bool { return true })
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.WithMine(ctx, d, e.ana.ID); err != nil {
			t.Fatal(err)
		}
		return d
	}
	if d := load(); d.Default != v.ID {
		t.Fatalf("por omisión: %v", d.Default)
	}
	if err := e.svc.DeleteMyView(ctx, e.board, e.ana.ID, v.ID); err != nil {
		t.Fatal(err)
	}
	if d := load(); d.Default != uuid.Nil {
		t.Fatalf("queda elegida una borrada: %v", d.Default)
	}

	for i := range boards.MaxMyViews {
		if _, err := e.svc.AddMyView(ctx, e.board, e.ana.ID, "v", boards.LayoutBoard, boards.ViewConfig{}); err != nil {
			t.Fatalf("vista %d: %v", i, err)
		}
	}
	if _, err := e.svc.AddMyView(ctx, e.board, e.ana.ID, "de más", boards.LayoutBoard, boards.ViewConfig{}); !errors.Is(err, boards.ErrMyViewLimit) {
		t.Fatalf("tope: %v", err)
	}
}
