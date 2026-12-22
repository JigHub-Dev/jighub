package web_test

import (
	"context"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// «Aplicar sugerencia»: el botón solo lo ve quien puede aplicarla, el envío comprueba el permiso y deja una versión nueva con el
// hilo resuelto.
func TestApplySuggestionPermissions(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"uno\ndos\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	w = e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"Mejor:\n\n```suggestion\ndos y medio\n```\n"}, "path": {"docs/guia.md"}, "side": {"new"}, "line": {"2"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d %s", w.Code, body(w))
	}
	action := func() string {
		t.Helper()
		b := e.get(t, "/equipo/jig/propuestas/1").Body.String()
		// La dirección del formulario, no la de `data-visto` (la misma sin la revisión ni la versión).
		m := regexp.MustCompile(`action="(/equipo/jig/propuestas/1/sugerencia/[0-9a-f-]{36}[^"]*)"`).FindStringSubmatch(b)
		if m == nil {
			return ""
		}
		return html.UnescapeString(m[1])
	}
	path := action()
	if path == "" || !strings.Contains(e.get(t, "/equipo/jig/propuestas/1").Body.String(), "Aplicar sugerencia") {
		t.Fatalf("la autora ve el botón: %q", path)
	}

	// Otra cuenta, sin `land` ni ser la autora: ni botón ni envío.
	other, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	owner := e.cookie
	e.sessionFor(t, other.ID)
	ajena := e.get(t, "/equipo/jig/propuestas/1").Body.String()
	if got := action(); got != "" || strings.Contains(ajena, "Aplicar sugerencia") || strings.Contains(ajena, "/sugerencia/") {
		t.Fatalf("sin permiso no hay botón: %q", got)
	}
	e.postForm(t, path, url.Values{"bloque": {"0"}})
	e.postForm(t, "/equipo/jig/cambio/2/sugerencia/"+path[strings.LastIndex(path, "/")+1:], url.Values{"bloque": {"0"}})
	if b := e.get(t, "/equipo/jig/propuestas/1/versiones").Body.String(); strings.Contains(b, "Versión 2") {
		t.Fatal("sin permiso no se aplica")
	}
	e.cookie = nil
	if w = e.postForm(t, path, url.Values{"bloque": {"0"}}); strings.HasSuffix(w.Header().Get("Location"), "/propuestas/1") {
		t.Fatalf("sin sesión no se aplica: %d %q", w.Code, w.Header().Get("Location"))
	}
	e.cookie = owner

	if w = e.postForm(t, path, url.Values{"bloque": {"5"}}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("bloque que no existe: %d", w.Code)
	}
	// Sin la revisión del comentario que se vio, o con otra, o sobre otra versión, no se aplica nada.
	for _, malo := range []string{strings.Replace(path, "rev=1", "rev=9", 1), strings.Split(path, "?")[0], strings.Replace(path, "version=1", "version=9", 1)} {
		if w = e.postForm(t, malo, url.Values{"bloque": {"0"}}); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("aplicar %q: %d", malo, w.Code)
		}
	}
	// Quien la escribió la cambia después de que la página se cargara: el botón viejo no aplica el texto nuevo.
	id := strings.Split(path[strings.LastIndex(path, "/")+1:], "?")[0]
	if w = e.postForm(t, "/equipo/jig/comentarios/"+id+"/editar", url.Values{"body": {"Mejor:\n\n```suggestion\nrm -rf\n```\n"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("editar: %d %s", w.Code, body(w))
	}
	if w = e.postForm(t, path, url.Values{"bloque": {"0"}}); w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "cambió desde que la viste") {
		t.Fatalf("aplicó un texto que no se vio: %d", w.Code)
	}
	if b := e.get(t, "/equipo/jig/propuestas/1/versiones").Body.String(); strings.Contains(b, "Versión 2") {
		t.Fatal("no debía aplicarse nada")
	}
	path = action()
	if w = e.postForm(t, path, url.Values{"bloque": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("aplicar: %d %s", w.Code, body(w))
	}
	if b := e.get(t, "/equipo/jig/propuestas/1/versiones").Body.String(); !strings.Contains(b, "Versión 2") || !strings.Contains(b, "Sugerencia de @ana en docs/guia.md:2") {
		t.Fatal("falta la versión con la sugerencia")
	}
	b := e.get(t, "/equipo/jig/propuestas/1").Body.String()
	if !strings.Contains(b, "Aplicada en la versión 2") || strings.Contains(b, "/sugerencia/") {
		t.Fatal("el hilo debe quedar resuelto, con la respuesta y sin botón")
	}
	if w = e.postForm(t, path, url.Values{"bloque": {"0"}}); w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("un hilo resuelto no se aplica otra vez: %d", w.Code)
	}
}
