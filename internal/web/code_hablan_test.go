package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Desde un archivo se ve qué conversaciones abiertas enlazan sus líneas, con dónde están en el @N que se mira.
// Desde unas líneas se abre una discusión con el enlace ya escrito.
func TestDiscusionConElEnlaceEscrito(t *testing.T) {
	e := newCodeEnv(t)
	expect(t, e.get(t, "/equipo/jig/discusiones/nueva?cuerpo=%3Chttp%3A%2F%2Fx%2Fequipo%2Fjig%2Farchivo%2F%403%2Fa.go%23L3%3E"), http.StatusOK,
		"&lt;http://x/equipo/jig/archivo/@3/a.go#L3&gt;")
}

func TestQuienHablaDeUnArchivo(t *testing.T) {
	e := newCodeEnv(t)
	expect(t, e.get(t, "/equipo/jig/archivo/@3/a.go"), http.StatusOK, `hx-get="/equipo/jig/hablan/@3/a.go"`)
	if b := body(e.get(t, "/equipo/jig/hablan/@3/a.go")); strings.Contains(b, "habla") {
		t.Errorf("sin menciones no sale nada:\n%s", b)
	}
	// El primer enlace va a la línea 1 de @1, que sigue; el segundo a la 3 de @1, que @3 reescribió.
	texto := "Mira http://localhost:8080/equipo/jig/archivo/@1/a.go#L1 y [esto](/equipo/jig/archivo/@1/a.go#L3)."
	w := e.post(t, "/equipo/jig/issues", url.Values{"titulo": {"<b>Revisar A</b>"}, "body": {texto}}, nil)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d %s", w.Code, body(w))
	}
	w = e.get(t, "/equipo/jig/hablan/@3/a.go")
	b := expect(t, w, http.StatusOK, `class="caja habla"`, `href="/equipo/jig/issues/1"`, "&lt;b&gt;Revisar A", `href="#L1"`, `data-habla="1-1"`,
		"líneas que ya no están así", `<span class="mono">@1</span>`)
	if strings.Contains(b, "<b>") || strings.Contains(b, "<html") || strings.Contains(b, "package a") {
		t.Errorf("escapado, solo el trozo y sin código:\n%s", b)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("la lista no se guarda: %q", cc)
	}
	if b := body(e.get(t, "/equipo/jig/hablan/@3/a.go?l=4-4")); strings.Contains(b, "issues/1") {
		t.Errorf("la línea 4 no la enlaza nadie:\n%s", b)
	}
	expect(t, e.get(t, "/equipo/jig/hablan/@3/a.go?l=1"), http.StatusOK, "issues/1")
	for _, p := range []string{"/equipo/jig/hablan/a.go", "/equipo/jig/hablan/@99/a.go", "/equipo/jig/hablan/@3/a.go?l=x"} {
		if w := e.get(t, p); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, quería 404", p, w.Code)
		}
	}

	// un comentario sin resolver en el diff de @3 sale en el archivo, con su enlace al hilo
	w = e.post(t, "/equipo/jig/cambio/3/comentarios", url.Values{"body": {"Esta llamada sobra"}, "path": {"a.go"}, "line": {"3"}, "side": {"new"}}, nil)
	if w.Code != http.StatusSeeOther && w.Code != http.StatusOK {
		t.Fatalf("comentar: %d %s", w.Code, body(w))
	}
	expect(t, e.get(t, "/equipo/jig/hablan/@3/a.go?l=3"), http.StatusOK, `href="/equipo/jig/cambio/3#c-`, "Sin resolver en @3", "Esta llamada sobra")

	// cerrado el issue, deja de salir
	if w := e.post(t, "/equipo/jig/issues/1/estado", url.Values{"accion": {"cerrar"}, "motivo": {"resuelto"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("cerrar: %d %s", w.Code, body(w))
	}
	if b := body(e.get(t, "/equipo/jig/hablan/@3/a.go")); strings.Contains(b, "issues/1") {
		t.Errorf("los cerrados no salen:\n%s", b)
	}
}
