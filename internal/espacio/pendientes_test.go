package espacio_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/espacio"
	"jighub/internal/store"
)

// La vuelta incremental toma lo nuevo y lo que avanzó, y deja lo que no cambió hasta su repaso diario.
func TestSoloSeReparteLoQueCambio(t *testing.T) {
	e := newEnv(t, 100)
	ctx := context.Background()
	ana := e.person("ana")
	org := e.org("ana", "gratis", ana)
	p := e.project(org, "app")
	id := org.ID
	toca := func() bool {
		t.Helper()
		ids, err := e.q.ListOrgsToSweep(ctx, -1) // fuera de toda tanda
		if err != nil {
			t.Fatal(err)
		}
		return slices.Contains(ids, id)
	}
	if !toca() {
		t.Fatal("un proyecto sin medir se reparte")
	}
	e.balance(espacio.Person(ana.ID))
	if toca() {
		t.Fatal("recién medido y sin cambios, no")
	}
	if err := e.q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 1}); err != nil {
		t.Fatal(err)
	}
	if !toca() {
		t.Fatal("el tronco avanzó")
	}
}
