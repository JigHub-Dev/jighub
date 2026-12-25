package pintor

import (
	"testing"
	"time"
)

// Un pintor sin nada que pintar no despierta: el vigilante solo mira mientras hay una pintada en curso.
func TestElVigilanteSoloMiraMientrasSePinta(t *testing.T) {
	g := newGuard(used())
	go g.watch()
	defer close(g.wake)
	for range 2 { // también en la segunda: la primera no lo deja encendido ni apagado para siempre
		before := g.looks.Load()
		g.begin(time.Minute)
		for end := time.Now().Add(5 * time.Second); g.looks.Load() < before+3; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("no vigila la pintada en curso")
			}
		}
		g.end()
		time.Sleep(50 * time.Millisecond) // la última mirada, que ya estaba en marcha
		still := g.looks.Load()
		time.Sleep(200 * time.Millisecond)
		if n := g.looks.Load() - still; n != 0 {
			t.Fatalf("sin nada que pintar miró %d veces en 200 ms", n)
		}
	}
}
