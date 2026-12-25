package issues_test

import (
	"context"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/jigd"
)

// Con el índice a medias (los más nuevos ya están, lo de en medio aún no), el `fixes` que llega después cierra igual.
func TestFixesInsideAnIndexGapStillCloses(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	n := e.create(t, e.cp, "Falla")
	reconcile := func() {
		t.Helper()
		if err := e.svc.Reconcile(ctx, e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie}); err != nil {
			t.Fatal(err)
		}
	}
	reconcile()
	e.land(t, 3, "land", "otra cosa", "", nil)
	reconcile()
	e.land(t, 1, "land", "primero", "", nil)
	e.land(t, 2, "land", "fixes #1", "", nil)
	reconcile()
	if i, err := e.svc.Get(ctx, e.cp, n); err != nil || i.Open() {
		t.Fatalf("el fixes del tramo que faltaba no cerró: %+v %v", i, err)
	}
}
