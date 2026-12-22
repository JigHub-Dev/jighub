package web_test

import (
	"strings"
	"sync/atomic"
	"testing"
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
