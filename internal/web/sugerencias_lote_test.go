package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/store"
)

// «Aplicar varias»: la lista y el envío piden lo mismo que aplicar una; entran todas en una versión o ninguna.
func TestAplicarVariasSugerencias(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"uno\ndos\ntres\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	for line, text := range map[string]string{"1": "primero", "3": "tercero"} {
		w = e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"```suggestion\n" + text + "\n```\n"}, "path": {"docs/guia.md"}, "side": {"new"}, "line": {line}})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("comentar: %d %s", w.Code, body(w))
		}
	}
	const list = "/equipo/jig/propuestas/1/sugerencias"
	if b := e.get(t, "/equipo/jig/propuestas/1").Body.String(); !strings.Contains(b, `href="`+list+`"`) {
		t.Fatal("junto a «Aplicar sugerencia» va el enlace a aplicar varias")
	}
	page := e.get(t, list).Body.String()
	var picked []string
	for _, m := range regexp.MustCompile(`name="s" value="([0-9a-f-]{36}:[0-9]+)"`).FindAllStringSubmatch(page, -1) {
		picked = append(picked, m[1])
	}
	if len(picked) != 2 || !strings.Contains(page, "docs/guia.md:3") {
		t.Fatalf("salen las dos: %v", picked)
	}
	versions := func() string { return e.get(t, "/equipo/jig/propuestas/1/versiones").Body.String() }

	other, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	owner := e.cookie
	e.sessionFor(t, other.ID)
	if got := e.get(t, list); got.Code < 400 {
		t.Fatalf("sin permiso no hay lista: %d", got.Code)
	}
	e.postForm(t, list, url.Values{"s": picked, "version": {"1"}})
	e.postForm(t, "/equipo/jig/cambio/2/sugerencias", url.Values{"s": picked})
	e.cookie = nil
	e.postForm(t, list, url.Values{"s": picked, "version": {"1"}})
	e.cookie = owner
	if strings.Contains(versions(), "Versión 2") {
		t.Fatal("sin permiso no se aplica")
	}

	// Una que no es lo que se vio, ninguna marcada u otra versión: no entra nada.
	stale := []string{picked[0], strings.Split(picked[1], ":")[0] + ":9"}
	for _, f := range []url.Values{{"s": stale, "version": {"1"}}, {"version": {"1"}}, {"s": picked, "version": {"9"}}} {
		if w = e.postForm(t, list, f); w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("aplicar %v: %d", f, w.Code)
		}
	}
	if strings.Contains(versions(), "Versión 2") {
		t.Fatal("no debía aplicarse nada")
	}
	if w = e.postForm(t, list, url.Values{"s": picked, "version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("aplicar: %d %s", w.Code, body(w))
	}
	if b := versions(); !strings.Contains(b, "Versión 2") || strings.Contains(b, "Versión 3") || !strings.Contains(b, "2 sugerencias de @ana en docs/guia.md") {
		t.Fatal("una sola versión con las dos")
	}
	if b := e.get(t, list).Body.String(); !strings.Contains(b, "No hay sugerencias abiertas") {
		t.Fatal("los dos hilos quedan resueltos")
	}
}
