package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestDescripcionViejaNoPisa(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/cambio/2"
	if w := e.post(t, base+"/descripcion", url.Values{"body": {"Primera"}, "base": {"0"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("describir: %d", w.Code)
	}
	if w := e.post(t, base+"/descripcion", url.Values{"body": {"Pisada"}, "base": {"0"}}, nil); w.Code != http.StatusConflict {
		t.Fatalf("sobre texto viejo: %d", w.Code)
	}
	if b := body(e.get(t, base)); !strings.Contains(b, "Primera") || strings.Contains(b, "Pisada") {
		t.Fatal("la descripción guardada cambió")
	}
}
