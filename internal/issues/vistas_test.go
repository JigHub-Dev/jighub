package issues_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"jighub/internal/issues"
)

func TestViews(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	v, err := e.svc.CreateView(ctx, e.ana.ID, "  Lo   mío ", "asignado:yo is:open")
	if err != nil || v.Name != "Lo mío" || v.Search == "" {
		t.Fatalf("crear: %+v %v", v, err)
	}
	if _, err := e.svc.CreateView(ctx, e.ana.ID, "lo mío", "is:open"); !errors.Is(err, issues.ErrViewTaken) {
		t.Fatalf("repetida: %v", err)
	}
	if _, err := e.svc.CreateView(ctx, e.ana.ID, "vacía", "  "); !errors.Is(err, issues.ErrFilterSearch) {
		t.Fatalf("sin búsqueda: %v", err)
	}
	// Las de otra cuenta no existen.
	if _, err := e.svc.UpdateView(ctx, e.bot.ID, v.ID, nil, nil); !errors.Is(err, issues.ErrView) {
		t.Fatalf("cambiar ajena: %v", err)
	}
	if err := e.svc.DeleteView(ctx, e.bot.ID, v.ID); !errors.Is(err, issues.ErrView) {
		t.Fatalf("borrar ajena: %v", err)
	}
	name := "Mías"
	if got, err := e.svc.UpdateView(ctx, e.ana.ID, v.ID, &name, nil); err != nil || got.Name != name || got.Search != v.Search {
		t.Fatalf("renombrar: %+v %v", got, err)
	}
	for n := 1; n < issues.MaxViews; n++ {
		if _, err := e.svc.CreateView(ctx, e.ana.ID, "v"+strconv.Itoa(n), "is:open"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.svc.CreateView(ctx, e.ana.ID, "una más", "is:open"); !errors.Is(err, issues.ErrViewLimit) {
		t.Fatalf("tope: %v", err)
	}
	list, err := e.svc.Views(ctx, e.ana.ID)
	if err != nil || len(list) != issues.MaxViews {
		t.Fatalf("lista: %d %v", len(list), err)
	}
	if err := e.svc.DeleteView(ctx, e.ana.ID, v.ID); err != nil {
		t.Fatal(err)
	}
}
