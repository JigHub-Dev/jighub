package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Marcar un cambio como de solo formato (code_formato_marcar.go) escribe la lista como un cambio más; quitarlo la deja vacía.
func TestMarcarSoloFormatoDesdeElCambio(t *testing.T) {
	e, toy := newEdEnv(t)
	const marcar = "/equipo/jig/cambio/2/formato"
	expect(t, e.get(t, "/equipo/jig/cambio/2"), 200, marcar, "Solo formato")
	expect(t, e.get(t, marcar), 200, "Marcar como solo formato")
	if n := toy.lands(); n != 0 {
		t.Fatalf("mirar no escribe: %d land", n)
	}

	edRedirect(t, e.postForm(t, marcar, url.Values{}), "/equipo/jig/cambio/3")
	if got, _ := toy.file(3, ".jighub/autoria-ignorar"); got != "@2\n" {
		t.Errorf("lista: %q", got)
	}
	expect(t, e.get(t, marcar), 200, "Quitar de la lista")
	expect(t, e.postForm(t, marcar, url.Values{}), http.StatusConflict, "ya está en la lista")

	edRedirect(t, e.postForm(t, marcar, url.Values{"accion": {"quitar"}}), "/equipo/jig/cambio/4")
	if got, _ := toy.file(4, ".jighub/autoria-ignorar"); got != "" {
		t.Errorf("lista sin @2: %q", got)
	}
	expect(t, e.postForm(t, marcar, url.Values{"accion": {"quitar"}}), http.StatusConflict, "no está en la lista")
	if n := toy.lands(); n != 2 {
		t.Errorf("dos cambios: %d land", n)
	}
}
