package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestReplyTemplatesWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	const page = "/equipo/jig/ajustes/plantillas-de-respuesta"
	if w := e.cpost(t, page, url.Values{"titulo": {"Pedir datos"}, "texto": {"Hola @{autor}, ¿qué versión de {proyecto} usas?"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %.300s", w.Code, body(w))
	}
	if b := body(e.get(t, page)); !strings.Contains(b, "Pedir datos") {
		t.Fatal("la plantilla se ve")
	}
	sel := body(e.get(t, "/ajustes/respuestas/selector?en=equipo%2Fjig&autor=carla&n=3"))
	for _, want := range []string{"Del proyecto", "Pedir datos", "Hola @carla, ¿qué versión de equipo/jig usas?"} {
		if !strings.Contains(sel, want) {
			t.Fatalf("el selector no tiene %q: %.600s", want, sel)
		}
	}
	// Repetir el título no guarda y dice por qué.
	if w := e.cpost(t, page, url.Values{"titulo": {"pedir DATOS"}, "texto": {"x"}}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("repetida: %d", w.Code)
	}
}
