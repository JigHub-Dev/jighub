package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// Recorrido de las respuestas guardadas por la web: crear, ver el selector en el cuadro de comentario, editar, borrar y los topes.
func TestSavedRepliesWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	base := "/equipo/jig/issues"

	// Sin ninguna: la pantalla lo dice y el selector invita a crear la primera.
	b := body(e.get(t, "/ajustes/respuestas"))
	for _, want := range []string{"Respuestas guardadas", "Todavía no guardaste ninguna", "Guardar respuesta", `href="/ajustes/respuestas"`} {
		if !strings.Contains(b, want) {
			t.Fatalf("la pantalla vacía no tiene %q", want)
		}
	}
	if s := body(e.get(t, "/ajustes/respuestas/selector")); !strings.Contains(s, "Guardar tu primera respuesta") || strings.Contains(s, "<html") {
		t.Fatalf("selector vacío: %.300s", s)
	}

	// Crear. Un título vacío vuelve a pintar con lo escrito y el motivo; no pierde el texto.
	empty := e.cpost(t, "/ajustes/respuestas", url.Values{"titulo": {" "}, "texto": {"Hola\n¿qué versión usas?"}})
	// El cuerpo de la respuesta se lee una sola vez: la segunda lectura llega vacía.
	if page := body(empty); empty.Code != http.StatusUnprocessableEntity || !strings.Contains(page, "entre 1 y 60 caracteres") || !strings.Contains(page, "qué versión usas") {
		t.Fatalf("título vacío: %d", empty.Code)
	}
	if w := e.cpost(t, "/ajustes/respuestas", url.Values{"titulo": {"Pedir más datos"}, "texto": {"Hola\n¿Qué versión usas?"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	if w := e.cpost(t, "/ajustes/respuestas", url.Values{"titulo": {"pedir más DATOS"}, "texto": {"otra"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(strings.ToLower(body(w)), "ya tienes una respuesta") {
		t.Fatalf("título repetido: %d", w.Code)
	}
	b = body(e.get(t, "/ajustes/respuestas"))
	if !strings.Contains(b, "Pedir más datos") || !strings.Contains(b, "Guardar cambios") || !strings.Contains(b, "Borrar respuesta") {
		t.Fatal("la lista muestra la respuesta con sus acciones")
	}

	// El cuadro de comentario de un issue trae el selector; la lista del selector lleva el texto en data-resp-texto.
	if w := e.post(t, base, url.Values{"titulo": {"Subasta lenta"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("crear issue: %d", w.Code)
	}
	ficha := body(e.get(t, base+"/1"))
	for _, want := range []string{`data-resp`, `data-resp-url="/ajustes/respuestas/selector?`, "Respuestas guardadas"} {
		if !strings.Contains(ficha, want) {
			t.Fatalf("el cuadro de comentario no tiene %q", want)
		}
	}
	sel := body(e.get(t, "/ajustes/respuestas/selector"))
	if !strings.Contains(sel, `class="resp-item"`) || !strings.Contains(sel, "Pedir más datos") || !strings.Contains(sel, "Qué versión usas") {
		t.Fatalf("selector: %.400s", sel)
	}

	// Editar y borrar.
	id := regexp.MustCompile(`id="resp-([0-9a-f-]{36})"`).FindStringSubmatch(b)
	if id == nil {
		t.Fatal("la fila lleva el id de la respuesta")
	}
	if w := e.cpost(t, "/ajustes/respuestas/"+id[1], url.Values{"titulo": {"Pedir datos"}, "texto": {"¿Qué versión?"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("editar: %d", w.Code)
	}
	if b = body(e.get(t, "/ajustes/respuestas")); !strings.Contains(b, "Pedir datos") || strings.Contains(b, "Pedir más datos") {
		t.Fatal("el cambio se ve")
	}
	if w := e.cpost(t, "/ajustes/respuestas/"+id[1], url.Values{"titulo": {""}, "texto": {"x"}}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("editar con título vacío: %d", w.Code)
	}
	if w := e.cpost(t, "/ajustes/respuestas/00000000-0000-0000-0000-000000000000", url.Values{"titulo": {"x"}, "texto": {"x"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("editar una que no existe avisa y vuelve: %d", w.Code)
	}
	if w := e.cpost(t, "/ajustes/respuestas/"+id[1]+"/borrar", nil); w.Code != http.StatusSeeOther {
		t.Fatalf("borrar: %d", w.Code)
	}
	if b = body(e.get(t, "/ajustes/respuestas")); strings.Contains(b, "Pedir datos") {
		t.Fatal("borrada")
	}
}

func TestSavedRepliesWebLimitAndAnonymous(t *testing.T) {
	e := newEnv(t)
	// Sin sesión no hay pantalla ni selector.
	for _, p := range []string{"/ajustes/respuestas", "/ajustes/respuestas/selector"} {
		if w := e.get(t, p); w.Code != http.StatusSeeOther && w.Code != http.StatusFound {
			t.Fatalf("anónimo en %s: %d", p, w.Code)
		}
	}
	e.login(t)
	for i := 0; i < 50; i++ {
		n := string(rune('a'+i/26)) + string(rune('a'+i%26))
		if w := e.cpost(t, "/ajustes/respuestas", url.Values{"titulo": {"Respuesta " + n}, "texto": {"texto " + n}}); w.Code != http.StatusSeeOther {
			t.Fatalf("la %d cabe: %d", i+1, w.Code)
		}
	}
	if w := e.cpost(t, "/ajustes/respuestas", url.Values{"titulo": {"Una más"}, "texto": {"x"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(body(w), "máximo de 50") {
		t.Fatalf("la 51: %d", w.Code)
	}
	if b := body(e.get(t, "/ajustes/respuestas")); !strings.Contains(b, "Llegaste al máximo de 50") || strings.Contains(b, "Guardar respuesta") {
		t.Fatal("con 50 ya no se ofrece el formulario")
	}
}
