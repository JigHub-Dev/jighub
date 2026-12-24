package web_test

import (
	"net/http"
	"net/url"
	"testing"
)

// Dos personas con «Cambiar el título» abierto: la segunda no pisa el título de la primera sin enterarse.
func TestCambiarElTituloNoPisaElDeOtra(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.postForm(t, "/equipo/jig/issues", url.Values{"titulo": {"Original"}, "body": {"Texto."}}), http.StatusSeeOther)
	const at = "/equipo/jig/issues/1"
	seen := campo(t, expect(t, e.get(t, at), 200), "titulo_antes")
	save := func(title string) url.Values { return url.Values{"titulo": {title}, "titulo_antes": {seen}} }
	expect(t, e.postForm(t, at+"/titulo", save("De la primera")), http.StatusSeeOther)
	expect(t, e.postForm(t, at+"/titulo", save("De la segunda")), http.StatusConflict, "Alguien lo cambió")
	expect(t, e.get(t, at), 200, `value="De la primera"`)
}
