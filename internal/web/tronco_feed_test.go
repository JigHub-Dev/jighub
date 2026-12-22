package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestFeedDelTronco(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.get(t, "/equipo/jig/tronco.atom")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/atom+xml") {
		t.Fatalf("feed: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if b := w.Body.String(); !strings.Contains(b, "<entry>") || !strings.Contains(b, "/equipo/jig/cambio/") {
		t.Errorf("sin cambios: %s", b)
	}
	if b := e.get(t, "/equipo/jig/tronco.atom?agente=nadie").Body.String(); strings.Contains(b, "<entry>") {
		t.Error("el filtro por agente no filtra")
	}
	if _, err := e.pool(t).Exec(context.Background(), `UPDATE projects SET visibility = 'private'`); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	if w := e.get(t, "/equipo/jig/tronco.atom"); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "<entry>") {
		t.Errorf("un anónimo lee el feed de un privado: %d", w.Code)
	}
}

// El feed de una ruta solo trae los cambios que la tocaron (codeJigd: README.md nace en @1; a.go cambia en los tres).
func TestFeedDeUnaRuta(t *testing.T) {
	e := newCodeEnv(t)
	for ruta, want := range map[string]int{"a.go": 3, "README.md": 1, "no/existe": 0} {
		w := e.get(t, "/equipo/jig/tronco.atom?ruta="+ruta)
		if b := w.Body.String(); w.Code != http.StatusOK || strings.Count(b, "<entry>") != want {
			t.Errorf("%s: %d, %d entradas, quería %d", ruta, w.Code, strings.Count(b, "<entry>"), want)
		}
	}
	if b := e.get(t, "/equipo/jig/tronco.atom?ruta=a.go&agente=luis").Body.String(); strings.Count(b, "<entry>") != 1 {
		t.Errorf("ruta y agente: %s", b)
	}
	if w := e.get(t, "/equipo/jig/tronco.atom?ruta=../x"); w.Code != http.StatusNotFound {
		t.Errorf("ruta con ..: %d", w.Code)
	}
}
