package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La página de un tronco es el destino de la tabla de troncos, del selector y de crear un tronco: tiene que estar en el enrutador.
func TestTroncoPaginaDeUnTronco(t *testing.T) {
	toy := &marcasToy{tip: 3}
	toy.prod.Store(1)
	e := newMarcasEnv(t, trunkJigd(t), toy)
	w := e.get(t, "/equipo/jig/troncos/ver?tronco=v1")
	b := body(w)
	if w.Code != http.StatusOK {
		t.Fatalf("tronco v1: %d %s", w.Code, b[:min(len(b), 300)])
	}
	// cada cambio lleva a su diff dentro del tronco y cada marcador al código en ese @N
	mustContain(t, "página de v1", b, "mantenimiento de la versión 1", "Cambios recientes", "nacimiento del tronco",
		`href="/equipo/jig/comparar/v1@1..2"`, `href="/equipo/jig/arbol/v1@1"`)
	if w := e.get(t, "/equipo/jig/troncos/ver?tronco=nada"); w.Code != http.StatusNotFound {
		t.Fatalf("un tronco que no existe: %d", w.Code)
	}
	// un @N fuera de rango se rechaza diciendo cuáles valen, junto al aviso al que la página se desplaza
	w = e.postForm(t, "/equipo/jig/marcadores", url.Values{"nombre": {"nuevo"}, "tipo": {"fixed"}, "cambio": {"99"}, "motivo": {"probar"}})
	b = body(w)
	if w.Code != http.StatusUnprocessableEntity || !strings.Contains(b, "de @1 a @3") || !strings.Contains(b, `id="troncos-alerta"`) {
		t.Fatalf("@N fuera de rango: %d", w.Code)
	}
}
