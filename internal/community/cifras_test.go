package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Las cifras guardadas se usan mientras sean del @N indexado; si el índice avanza, la tarjeta vuelve a calcularse.
func TestTarjetaConCifrasGuardadas(t *testing.T) {
	e := newEnv(t)
	lands := func() int {
		t.Helper()
		cards, err := e.svc.CardsOf(e.ctx, []uuid.UUID{e.proj.ID})
		if err != nil || len(cards) != 1 {
			t.Fatalf("tarjeta: %d %v", len(cards), err)
		}
		return cards[0].Lands
	}
	tip := func(n int64) {
		t.Helper()
		if err := e.q.SetIndexState(e.ctx, store.SetIndexStateParams{ProjectID: e.proj.ID, IndexedTip: n}); err != nil {
			t.Fatal(err)
		}
	}
	e.land(t, e.proj, 1, "a", "ana", "t", time.Hour)
	tip(1)
	if err := e.q.RefreshProjectFigures(e.ctx, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	e.land(t, e.proj, 2, "a", "ana", "t", time.Hour)
	if n := lands(); n != 1 {
		t.Fatalf("con las guardadas: %d", n)
	}
	tip(2)
	if n := lands(); n != 2 {
		t.Fatalf("con el índice por delante: %d", n)
	}
}

// Lo que entra después del último verde queda señalado en la tarjeta, con las cifras guardadas y sin ellas.
func TestTarjetaConLoUltimoSinProbar(t *testing.T) {
	e := newEnv(t)
	sinCubrir := func() bool {
		t.Helper()
		cards, err := e.svc.CardsOf(e.ctx, []uuid.UUID{e.proj.ID})
		if err != nil || len(cards) != 1 {
			t.Fatalf("tarjeta: %d %v", len(cards), err)
		}
		return cards[0].SinCubrir
	}
	tip := func(n int64) {
		t.Helper()
		if err := e.q.SetIndexState(e.ctx, store.SetIndexStateParams{ProjectID: e.proj.ID, IndexedTip: n}); err != nil {
			t.Fatal(err)
		}
	}
	e.land(t, e.proj, 1, "a", "ana", "t", time.Hour)
	tip(1)
	e.run(t, e.proj, 30*time.Minute, true, 1)
	if sinCubrir() {
		t.Fatal("el verde cubre la punta")
	}
	e.land(t, e.proj, 2, "a", "ana", "t", time.Minute)
	tip(2)
	if !sinCubrir() {
		t.Fatal("@2 entró después del verde")
	}
	if err := e.q.RefreshProjectFigures(e.ctx, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if !sinCubrir() {
		t.Fatal("con las cifras guardadas")
	}
}
