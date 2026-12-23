package boards_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/boards"
)

func TestAddMatching(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	one := e.issue(t, e.cp, "subasta lenta")
	e.issue(t, e.cp, "subasta rota")
	e.issue(t, e.cp, "otra cosa")
	e.issue(t, e.cp2, "subasta de otro proyecto")
	e.add(t, e.p1, one.Number)

	m, err := e.svc.AddMatching(ctx, e.board, e.cp, "is:open subasta", "ana", e.actor)
	if err != nil || m.Added != 1 || m.Already != 1 || m.Remaining != 0 {
		t.Fatalf("añadir: %+v %v", m, err)
	}
	// Repetirlo no duplica.
	if m, err = e.svc.AddMatching(ctx, e.board, e.cp, "is:open subasta", "ana", e.actor); err != nil || m.Added != 0 || m.Already != 2 {
		t.Fatalf("repetir: %+v %v", m, err)
	}
	if _, err := e.svc.AddMatching(ctx, e.board, e.cp, "  ", "ana", e.actor); !errors.Is(err, boards.ErrMatchSearch) {
		t.Fatalf("sin búsqueda: %v", err)
	}
}
