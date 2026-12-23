package web_test

import (
	"net/http"
	"testing"
)

func TestCompararDosMarcadores(t *testing.T) {
	toy := &marcasToy{tip: 3}
	toy.prod.Store(2)
	e := newMarcasEnv(t, codeJigd(t), toy)
	w := e.get(t, "/equipo/jig/comparar?de=@v1.0&a=produccion")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/comparar/@1..@2" {
		t.Fatalf("%d %q", w.Code, w.Header().Get("Location"))
	}
	if w := e.get(t, "/equipo/jig/comparar?de=@nada&a=@2"); w.Code != http.StatusBadRequest {
		t.Fatalf("un marcador que no existe: %d", w.Code)
	}
}
