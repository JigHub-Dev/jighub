package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Dos con «Ajustes» abierto sobre el mismo tablero: el segundo no pisa lo que guardó el primero.
func TestAjustesDeUnTableroNoPisanLosDeOtro(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const base = "/equipo/tableros/1"
	if w := e.post(t, "/equipo/tableros", url.Values{"titulo": {"Plan"}, "visibilidad": {"internal"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	save := func(desc string) int {
		return e.post(t, base+"/ajustes", url.Values{"titulo": {"Plan"}, "descripcion": {desc}, "titulo_antes": {"Plan"}, "descripcion_antes": {""}}, nil).Code
	}
	if c := save("De la primera."); c != http.StatusSeeOther {
		t.Fatalf("primera: %d", c)
	}
	if c := save("De la segunda."); c != http.StatusConflict {
		t.Fatalf("segunda: %d", c)
	}
	expect(t, e.get(t, base+"/ajustes"), 200, `value="De la primera."`)
}
