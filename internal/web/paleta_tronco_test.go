package web_test

import (
	"net/url"
	"strings"
	"testing"
)

// «Ir a un archivo» desde otro tronco mira los archivos de ese tronco; un tronco que no existe vuelve a principal.
func TestPaletaIrAUnArchivoDeOtroTronco(t *testing.T) {
	e := newTrunkEnv(t)
	ir := func(q, tronco string) string {
		t.Helper()
		w := e.get(t, "/paleta?"+url.Values{"solo": {"archivos"}, "q": {q}, "en": {"equipo/jig"}, "tronco": {tronco}}.Encode())
		if w.Code != 200 {
			t.Fatalf("paleta %q en %q: %d", q, tronco, w.Code)
		}
		return body(w)
	}
	mustContain(t, "en v1", ir("notas", "v1"), `/equipo/jig/archivo/v1@tip/notas.txt`, "Tronco v1")
	if b := ir("notas", "nohay"); strings.Contains(b, "notas.txt") {
		t.Errorf("un tronco que no existe no enseña lo de v1: %s", b)
	}
}
