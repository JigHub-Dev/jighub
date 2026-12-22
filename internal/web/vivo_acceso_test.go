package web

import "testing"

// Ataque: abrir flujos en vivo sin parar para agotar conexiones y consultas.
func TestTopeDeFlujosEnVivo(t *testing.T) {
	var l liveState
	limits := map[string]int{"ip:203.0.113.9": 3, "u:ana": 2}
	var open []func()
	for range 2 {
		release, ok := l.take(limits)
		if !ok {
			t.Fatal("dentro del tope tiene que abrir")
		}
		open = append(open, release)
	}
	if _, ok := l.take(limits); ok {
		t.Error("la cuenta pasa de su tope")
	}
	// Lo rechazado no ocupa sitio, y otra cuenta de la misma IP cabe hasta el tope de la IP.
	other := map[string]int{"ip:203.0.113.9": 3, "u:beto": 2}
	if _, ok := l.take(other); !ok {
		t.Error("queda sitio en la IP")
	}
	if _, ok := l.take(other); ok {
		t.Error("la IP pasa de su tope")
	}
	open[0]()
	if _, ok := l.take(limits); !ok {
		t.Error("cerrar un flujo libera su sitio")
	}
}
