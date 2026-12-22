package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La ficha del original lista sus duplicados y deja de hacerlo al reabrirlos.
func TestFichaListaLosDuplicados(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"
	for _, title := range []string{"El original", "El repetido"} {
		if w := e.post(t, base, url.Values{"titulo": {title}, "plantilla": {"-"}}, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("crear %q: %d", title, w.Code)
		}
	}
	if b := body(e.get(t, base+"/1")); strings.Contains(b, "Duplicados de este issue") {
		t.Fatal("sin duplicados no hay caja")
	}
	e.post(t, base+"/2/estado", url.Values{"accion": {"cerrar"}, "motivo": {"duplicado"}, "duplicado": {"#1"}}, nil)
	b := body(e.get(t, base+"/1"))
	if !strings.Contains(b, "Duplicados de este issue") || !strings.Contains(b, "El repetido") || !strings.Contains(b, "marcó como duplicado de este issue a") {
		t.Fatal("el original no muestra su duplicado")
	}
	e.post(t, base+"/2/estado", url.Values{"accion": {"reabrir"}}, nil)
	b = body(e.get(t, base+"/1"))
	if strings.Contains(b, "Duplicados de este issue") || !strings.Contains(b, "quitó de los duplicados de este issue a") {
		t.Fatal("al reabrir sigue listado")
	}
}
