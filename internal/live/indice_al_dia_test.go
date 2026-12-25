package live

import (
	"context"
	"testing"

	"jighub/internal/jigd"
)

// Solo se da por al día el índice del que se sabe todo: con el flujo abierto, sin nada por leer ni a medias y siendo el líder.
func TestElIndiceSoloEstaAlDiaSiNoFaltaNada(t *testing.T) {
	e := nuevaEscena(t)
	e.jig.with(func() { e.jig.marks = marca("e1", 5) })
	e.arranca("v1")
	lider := true
	e.w.Lider = func() bool { return lider }
	e.w.streaming.Store(true)
	is := func(want bool, when string) {
		t.Helper()
		if got := e.w.IndexCurrent(e.p.ID); got != want {
			t.Fatalf("%s: al día = %v", when, got)
		}
	}
	is(false, "sin comparar las marcas")
	e.compara(t)
	is(false, "con la lectura entera en la cola")
	e.lee(t)
	is(true, "leído")

	e.jig.with(func() { e.jig.tip, e.jig.broken = 4, map[string]bool{"log": true} })
	_ = e.w.deliver(jigd.Event{Project: "jig", Type: "land_entered", Seq: 6})
	is(false, "entró un cambio")
	want := e.w.take(e.p.ID, false)
	is(false, "mientras se lee")
	if err := e.w.step(context.Background(), e.p, want); err == nil {
		t.Fatal("el registro estaba roto")
	}
	is(false, "no se pudo leer")
	e.jig.with(func() { e.jig.broken = nil })
	e.lee(t)
	is(true, "leído al repetir")
	if state, err := e.q.GetIndexState(context.Background(), e.p.ID); err != nil || state.IndexedTip != 4 {
		t.Fatalf("y el índice llega a la punta: %d %v", state.IndexedTip, err)
	}

	e.w.streaming.Store(false)
	is(false, "con el flujo cortado")
	e.w.streaming.Store(true)
	lider = false
	is(false, "de suplente")
	lider = true
	_ = e.w.deliver(jigd.Event{Type: "reset"})
	is(false, "tras un hueco")
}
