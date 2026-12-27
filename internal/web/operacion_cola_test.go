package web_test

import (
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/salud"
)

// /listo pasa a 503 mientras el supervisor dice que la cola de trabajos está caída, y vuelve a 200 cuando se recupera.
// /salud solo informa: no cambia de código, para que el contenedor no se reinicie por una cola que el supervisor ya reinicia.
func TestReadyFollowsQueueHealth(t *testing.T) {
	e := newEnv(t)
	var up atomic.Bool
	up.Store(true)
	e.srv.SetQueueHealth(up.Load)

	if w := e.get(t, "/listo"); w.Code != 200 {
		t.Fatalf("/listo con la cola arriba: %d %s", w.Code, body(w))
	}
	up.Store(false)
	w := e.get(t, "/listo")
	if w.Code != 503 || !strings.Contains(body(w), `"cola":"caída"`) {
		t.Fatalf("/listo con la cola caída: %d %s", w.Code, body(w))
	}
	if w := e.get(t, "/salud"); w.Code != 200 || !strings.Contains(body(w), `"cola":"caída"`) {
		t.Fatalf("/salud debe informar la cola sin dar 503: %d %s", w.Code, body(w))
	}
	up.Store(true)
	if w := e.get(t, "/listo"); w.Code != 200 {
		t.Fatalf("/listo tras recuperarse la cola: %d %s", w.Code, body(w))
	}
}

// Un disco lleno se dice en las sondas y no cambia su código: reiniciar no libera sitio.
func TestDiscoLlenoSeDiceSinDar503(t *testing.T) {
	e := newEnv(t)
	pct := 99
	e.srv.SetHealth(&salud.Vigia{Pool: e.pl, Disco: func() (int, error) { return pct, nil }})
	for _, path := range []string{"/salud", "/listo"} {
		w := e.get(t, path)
		if got := body(w); w.Code != 200 || !strings.Contains(got, `"disco":"lleno"`) || !strings.Contains(got, "Reiniciar no libera sitio") {
			t.Fatalf("%s con el disco lleno: %d %s", path, w.Code, got)
		}
	}
	pct = 85
	if got := body(e.get(t, "/salud")); !strings.Contains(got, `"disco":"casi lleno"`) {
		t.Fatalf("/salud al 85 %%: %s", got)
	}
	pct = 40
	if got := body(e.get(t, "/salud")); !strings.Contains(got, `"disco":"ok"`) || strings.Contains(got, "que_hacer") {
		t.Fatalf("/salud con sitio: %s", got)
	}
}

// La sonda de vida contesta con la base caída, y por la IP con la que la pide quien vigila.
func TestSondaDeVidaSinBase(t *testing.T) {
	e := newEnv(t)
	e.pl.Close()
	if w := e.get(t, "/salud/vivo"); w.Code != 200 || body(w) != "ok\n" {
		t.Fatalf("/salud/vivo sin base: %d %s", w.Code, body(w))
	}
	if w := e.get(t, "/salud"); w.Code != 503 {
		t.Fatalf("/salud sin base: %d %s", w.Code, body(w))
	}
}
