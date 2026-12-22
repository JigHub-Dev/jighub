package proposals

import (
	"fmt"
	"testing"
)

// Una ráfaga sobre la misma propuesta deja una goroutine y una sola subida pendiente; entre propuestas no pasan de maxKicks.
func TestKicksNoAcumulan(t *testing.T) {
	var k kicks
	runs, last := 0, 0
	if !k.add("p#1", "ana", func() { runs++ }) {
		t.Fatal("la primera arranca")
	}
	for i := range 100 {
		if k.add("p#1", "ana", func() { runs, last = runs+1, i }) {
			t.Fatal("con una en marcha no arranca otra")
		}
	}
	k.drain("p#1")
	if runs != 1 || last != 99 {
		t.Fatalf("corrieron %d, la última %d", runs, last)
	}
	started := 0
	for i := range 3 * maxKicks {
		if k.add(fmt.Sprint(i), fmt.Sprint("cuenta", i), func() {}) {
			started++
		}
	}
	if started != maxKicks || len(k.next) != maxKicks {
		t.Fatalf("arrancaron %d, quedan %d", started, len(k.next))
	}
}

// Ataque: una cuenta con muchas propuestas no ocupa los huecos de las demás, y lo suyo que espera no se pierde.
func TestKicksTopePorCuenta(t *testing.T) {
	var k kicks
	ran := map[string]bool{}
	add := func(key, payer string) bool { return k.add(key, payer, func() { ran[key] = true }) }
	started := []string{}
	for i := range 40 {
		if key := fmt.Sprint("atacante", i); add(key, "atacante") {
			started = append(started, key)
		}
	}
	if len(started) != maxKicksPerPayer {
		t.Fatalf("una cuenta arrancó %d", len(started))
	}
	if !add("ajena", "beto") {
		t.Fatal("el tope de una cuenta no frena a otra")
	}
	if !k.queued("atacante39") || k.queued("nadie") {
		t.Fatal("lo que no tiene hueco espera")
	}
	for _, key := range started {
		k.drain(key)
	}
	k.drain("ajena")
	if len(ran) != 41 || len(k.next) != 0 || len(k.waiting) != 0 || len(k.held) != 0 {
		t.Fatalf("corrieron %d; quedan %d en marcha y %d esperando", len(ran), len(k.next), len(k.waiting))
	}
}
