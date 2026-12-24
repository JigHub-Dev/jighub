package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// Dos con «Editar» abierto sobre el mismo comentario: el segundo no pisa lo que guardó el primero.
func TestEditarUnComentarioNoPisaElDeOtro(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.postForm(t, "/equipo/jig/issues", url.Values{"titulo": {"Uno"}, "body": {"Texto."}}), http.StatusSeeOther)
	const at = "/equipo/jig/issues/1"
	expect(t, e.postForm(t, at+"/comentarios", url.Values{"body": {"Comentario."}}), http.StatusSeeOther)
	opened := expect(t, e.get(t, at), 200)
	// Sin esto htmx encola el segundo clic y «Responder» deja dos respuestas.
	if !regexp.MustCompile(`<form class="form-com" method="post" action="` + at + `/comentarios" hx-sync="this:drop"`).MatchString(opened) {
		t.Error("el formulario de respuesta no descarta el doble envío")
	}
	m := regexp.MustCompile(`action="(/equipo/jig/comentarios/[^/"]+/editar)"`).FindStringSubmatch(opened)
	if m == nil {
		t.Fatal("no hay formulario de edición")
	}
	save := func(body string) url.Values { return url.Values{"body": {body}, "base": {"1"}} }
	expect(t, e.postForm(t, m[1], save("Lo de la primera.")), http.StatusSeeOther)
	expect(t, e.postForm(t, m[1], save("Lo de la segunda.")), http.StatusConflict, "Alguien lo cambió")
	expect(t, e.get(t, at), 200, ">Lo de la primera.</textarea>")
	// Si lo borraron mientras tanto, se dice eso y no «es un fallo nuestro».
	expect(t, e.postForm(t, strings.TrimSuffix(m[1], "/editar")+"/borrar", nil), http.StatusSeeOther)
	expect(t, e.postForm(t, m[1], save("Sobre uno borrado.")), http.StatusNotFound, "Se borró mientras lo editabas")
}
