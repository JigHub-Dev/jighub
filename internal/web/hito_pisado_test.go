package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"testing"
)

// Dos con «Editar» abierto sobre el mismo hito: el segundo no pisa lo que guardó el primero.
func TestEditarUnHitoNoPisaElDeOtro(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.postForm(t, "/equipo/jig/hitos", url.Values{"titulo": {"Uno"}, "descripcion": {"a\r\nb"}}), http.StatusSeeOther)
	m := regexp.MustCompile(`hitos\?editar=([0-9a-f-]+)`).FindStringSubmatch(expect(t, e.get(t, "/equipo/jig/hitos"), 200))
	if m == nil {
		t.Fatal("no hay «Editar»")
	}
	at := "/equipo/jig/hitos/" + m[1] + "/editar"
	save := func(desc string) url.Values {
		return url.Values{"titulo": {"Uno"}, "descripcion": {desc}, "titulo_antes": {"Uno"}, "descripcion_antes": {"a\r\nb"}}
	}
	expect(t, e.postForm(t, at, save("De la primera.")), http.StatusSeeOther)
	expect(t, e.postForm(t, at, save("De la primera.")), http.StatusSeeOther) // doble clic: no es un choque
	expect(t, e.postForm(t, at, save("De la segunda.")), http.StatusConflict, "Alguien lo cambió")
	expect(t, e.get(t, "/equipo/jig/hitos?editar="+m[1]), 200, ">De la primera.</textarea>")
}
