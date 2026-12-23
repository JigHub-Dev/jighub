package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Buscar y reemplazar (code_reemplazar.go): el GET dice qué cambia y no escribe; confirmar entra lo marcado en un solo cambio.

const reemplazarRuta = "/equipo/jig/reemplazar"

func TestReemplazarEnUnSoloCambio(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.poner(map[string]string{"docs/uno.md": "viejo nombre\n", "docs/dos.md": "viejo otra vez\n"}) // @3

	expect(t, e.get(t, reemplazarRuta), 200, "Buscar y reemplazar", "Ver qué cambiaría")
	expect(t, e.get(t, reemplazarRuta+"?buscar=viejo&nuevo=nuevo"), 200, "2 coincidencias en 2 archivos, sobre @3.",
		"docs/uno.md", "docs/dos.md", `name="visto" value="3"`, "Reemplazar en el tronco")
	if n := toy.lands(); n != 0 {
		t.Fatalf("mirar no escribe: %d land", n)
	}

	// Solo entra lo marcado.
	form := url.Values{"buscar": {"viejo"}, "nuevo": {"nuevo"}, "visto": {"3"}, "archivo": {"docs/uno.md"}, "motivo": {"cambia el nombre"}}
	edRedirect(t, e.postForm(t, reemplazarRuta, form), "/equipo/jig/cambio/4")
	if got, _ := toy.file(4, "docs/uno.md"); got != "nuevo nombre\n" {
		t.Errorf("uno en @4: %q", got)
	}
	if got, _ := toy.file(4, "docs/dos.md"); got != "viejo otra vez\n" {
		t.Errorf("dos no estaba marcado: %q", got)
	}
	if n := toy.lands(); n != 1 {
		t.Fatalf("un solo cambio: %d land", n)
	}
	if toy.landArg(0, "base") != "@3" {
		t.Errorf("base: %q", toy.landArg(0, "base"))
	}

	// Sin marcar nada no se escribe.
	form.Del("archivo")
	expect(t, e.postForm(t, reemplazarRuta, form), http.StatusUnprocessableEntity, "Marca al menos un archivo")
	if n := toy.lands(); n != 1 {
		t.Fatalf("no debe llegar a jig: %d land", n)
	}
}

func TestReemplazarQuienNoPuede(t *testing.T) {
	e, toy := newEdEnv(t)
	privadoConOtro(t, e)
	ajena, _ := e.conRol(t, "bea", "otro", "maintainer") // llega a otro proyecto, no a este
	form := url.Values{"buscar": {"func"}, "nuevo": {"fn"}, "visto": {"2"}, "archivo": {"a.go"}, "motivo": {"colado"}}
	if w := ajena.get(t, reemplazarRuta+"?buscar=func&nuevo=fn"); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "func B") {
		t.Errorf("GET: %d %.200s", w.Code, w.Body.String())
	}
	if w := ajena.postForm(t, reemplazarRuta, form); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "func B") {
		t.Errorf("POST: %d %.200s", w.Code, w.Body.String())
	}
	if n := toy.lands(); n != 0 {
		t.Fatalf("no debe llegar a jig: %d land", n)
	}
}

// En varios proyectos: una propuesta por proyecto, nunca directo al tronco, y después su estado.
func TestReemplazarEnVariosProyectos(t *testing.T) {
	e, toy := newEdEnv(t)
	const ruta = "/orgs/equipo/reemplazar"
	expect(t, e.get(t, ruta), 200, "Reemplazar en varios proyectos", `name="p" value="jig"`)
	expect(t, e.get(t, ruta+"?buscar=func&nuevo=fn&p=jig"), 200, `name="ver" value="jig@2"`, "Proponer en cada proyecto")

	w := e.postForm(t, ruta, url.Values{"buscar": {"func"}, "nuevo": {"fn"}, "ver": {"jig@2"}, "clave": {"una"}, "motivo": {"fn en vez de func"}})
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/orgs/equipo/reemplazos/") {
		t.Fatalf("aplicar: %d %q %.300s", w.Code, to, body(w))
	}
	if n := toy.lands(); n != 0 {
		t.Fatalf("no entra al tronco: %d land", n)
	}
	expect(t, e.get(t, to), 200, "fn en vez de func", "Propuesta abierta", "/equipo/jig/propuestas/")
	expect(t, e.get(t, "/orgs/equipo/reemplazos"), 200, "fn en vez de func", "propuesta abierta: 1")

	// Quien no es de la organización no llega a nada de esto.
	ajena, _ := e.account(t, "bea", "", "")
	for _, p := range []string{ruta, to, "/orgs/equipo/reemplazos"} {
		if w := ajena.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("GET %s desde fuera: %d", p, w.Code)
		}
	}
}
