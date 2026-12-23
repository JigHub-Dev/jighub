package issues_test

import (
	"context"
	"errors"
	"testing"

	"jighub/internal/issues"
)

// Las guardadas de discusiones y de proyectos van aparte de las de issues y se guardan como se escribieron.
func TestBusquedasGuardadasPorClase(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	const search = "despliegue is:sin-responder categoria:preguntas"
	v, err := e.svc.CreateViewOf(ctx, e.ana.ID, issues.ViewDiscussions, "sin responder", "  "+search+"  ")
	if err != nil || v.Kind != issues.ViewDiscussions || v.Search != search {
		t.Fatalf("guardar: %+v %v", v, err)
	}
	if mine, err := e.svc.Views(ctx, e.ana.ID); err != nil || len(mine) != 0 {
		t.Fatalf("no son de issues: %v %v", mine, err)
	}
	other := "lenguaje:go is:verde"
	if got, err := e.svc.UpdateView(ctx, e.ana.ID, v.ID, nil, &other); err != nil || got.Search != other || got.Kind != issues.ViewDiscussions {
		t.Fatalf("cambiar: %+v %v", got, err)
	}
	if _, err := e.svc.CreateViewOf(ctx, e.ana.ID, "otra", "x", "y"); !errors.Is(err, issues.ErrViewKind) {
		t.Fatalf("clase que no existe: %v", err)
	}
	list, err := e.svc.ViewsOf(ctx, e.ana.ID, issues.ViewDiscussions)
	if err != nil || len(list) != 1 {
		t.Fatalf("las de discusiones: %v %v", list, err)
	}
}
