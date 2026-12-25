package web_test

// Las vías de la web que faltaban en el censo de internal/escritura/vias_claves_test.go: cada una con una clave de mentira.

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// claveDeMentira tiene la forma de una clave y no lo es; se arma aquí para que no esté escrita en ningún archivo.
func claveDeMentira() string { return "AKIA" + "Q7RXM2PL9KD4WZTN" }

func conClaveDeMentira() string { return "package a\n\nconst k = \"" + claveDeMentira() + "\"\n" }

func sinEntrada(t *testing.T, toy *edToy) {
	t.Helper()
	if n := toy.lands(); n != 0 {
		t.Fatalf("la clave llegó a jig: %d land", n)
	}
}

func TestViaClaveProponerDesdeElEditor(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	f := edForm("proponer", 2, edHash(edA2), "a.go", "a.go", conClaveDeMentira(), "una clave")
	expect(t, e.postForm(t, "/equipo/jig/editar", f), http.StatusUnprocessableEntity, "parece una clave", `name="secreto" value="a.go"`)
	sinEntrada(t, toy)
	if w := e.get(t, "/equipo/jig/propuestas/1"); w.Code != http.StatusNotFound {
		t.Errorf("no debía crearse la propuesta: %d", w.Code)
	}
}

func TestViaClaveVarios(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	for _, accion := range []string{"guardar", "proponer"} {
		form := variosForm(t, accion, map[string]any{"orig": "", "ruta": "nuevo.go", "base": 2, "hash": "", "texto": conClaveDeMentira()})
		b := expect(t, e.postForm(t, "/equipo/jig/varios", form), http.StatusConflict, "parece que hay claves", "nuevo.go")
		if strings.Contains(b, `"href"`) || strings.Contains(b, claveDeMentira()) {
			t.Errorf("%s: %s", accion, b)
		}
	}
	sinEntrada(t, toy)
	if w := e.get(t, "/equipo/jig/propuestas/1"); w.Code != http.StatusNotFound {
		t.Errorf("no debía crearse la propuesta: %d", w.Code)
	}
}

func TestViaClaveRestaurarArchivo(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	const limpio = "package a\n"
	toy.poner(map[string]string{"conf.go": conClaveDeMentira()})    // @3
	toy.externo("luis", "quita la clave", "conf.go", limpio, false) // @4
	form := restForm(3, edHash(limpio), "vuelve")
	expect(t, e.postForm(t, "/equipo/jig/restaurar/conf.go", form), http.StatusUnprocessableEntity, `name="secreto" value="conf.go"`)
	sinEntrada(t, toy)
}

func TestViaClaveReemplazar(t *testing.T) {
	e, toy := newEdEnv(t)
	toy.conReglas()
	toy.poner(map[string]string{"docs/uno.md": "MARCA\n"}) // @3
	form := url.Values{"buscar": {"MARCA"}, "nuevo": {claveDeMentira()}, "visto": {"3"}, "archivo": {"docs/uno.md"}, "motivo": {"cambia la marca"}}
	expect(t, e.postForm(t, "/equipo/jig/reemplazar", form), http.StatusUnprocessableEntity, `name="secreto" value="docs/uno.md"`)
	sinEntrada(t, toy)
}

func TestViaClaveSubirProponiendo(t *testing.T) {
	e := newSubEnv(t)
	e.toy.conReglas()
	b, ctype := subBody(t, subForm("una clave"), []subFile{{"conf.go", conClaveDeMentira()}})
	if w := e.send(t, "/equipo/jig/subir?accion=proponer", b.Bytes(), ctype, subJSON); w.Code != http.StatusConflict {
		t.Fatalf("sin confirmar: %d %.600s", w.Code, body(w))
	}
	sinEntrada(t, e.toy)
	if w := e.get(t, "/equipo/jig/propuestas/1"); w.Code != http.StatusNotFound {
		t.Errorf("no debía crearse la propuesta: %d", w.Code)
	}
}

// La subida lee lo que guardó en disco: también ahí la clave puede estar lejos del principio.
func TestViaClaveSubirLejosDelPrincipio(t *testing.T) {
	e := newSubEnv(t)
	e.toy.conReglas()
	late := strings.Repeat("// relleno\n", 8000) + "const k = \"" + claveDeMentira() + "\"\n"
	expect(t, e.upload(t, subForm("una clave lejos"), nil, subFile{"conf.go", late}), http.StatusConflict,
		"en la línea 8001", `name="secreto" value="conf.go"`)
	sinEntrada(t, e.toy)
}
