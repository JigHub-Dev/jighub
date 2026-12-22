package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Poner y sacar de la cola de agentes varios a la vez desde la lista.
func TestIssuesBulkQueueWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	for _, title := range []string{"Pieza uno", "Pieza dos"} {
		if w := e.post(t, base, url.Values{"titulo": {title}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %s: %d", title, w.Code)
		}
	}
	if b := body(e.get(t, base)); !strings.Contains(b, "Poner en la cola de agentes…") {
		t.Fatal("la barra de lote no ofrece la cola")
	}
	lote := func(v url.Values) string {
		w := e.post(t, base+"/lote", v, nil)
		if w.Code != http.StatusSeeOther {
			t.Fatalf("lote: %d", w.Code)
		}
		return strings.Join(w.Header().Values("Set-Cookie"), ";")
	}
	if c := lote(url.Values{"n": {"1", "2"}, "accion": {"cola"}, "valor-prioridad": {"alta"}}); !strings.Contains(c, "lote-cola-puesto") {
		t.Fatalf("poner: %s", c)
	}
	b := body(e.get(t, base+"/cola"))
	for _, want := range []string{"Pieza uno", "Pieza dos"} {
		if !strings.Contains(b, want) {
			t.Fatalf("la cola no enseña %q", want)
		}
	}
	if c := lote(url.Values{"n": {"1", "2"}, "accion": {"sacar-cola"}}); !strings.Contains(c, "lote-cola-sacado") {
		t.Fatalf("sacar: %s", c)
	}
	if c := lote(url.Values{"n": {"1"}, "accion": {"sacar-cola"}}); !strings.Contains(c, "lote-cola-igual") {
		t.Fatalf("sacar lo que no está: %s", c)
	}
}
