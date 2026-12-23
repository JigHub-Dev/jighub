package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La web pide y retira un resumen; sin conversación larga ni petición, no enseña la tarjeta.
func TestResumenDeConversacionWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Uno"}, "body": {"descripción"}}), http.StatusSeeOther)
	const issue = "/equipo/jig/issues/1"
	if b := body(e.get(t, issue)); strings.Contains(b, `id="resumen"`) {
		t.Fatal("una conversación corta no ofrece resumen")
	}
	expect(t, e.cpost(t, issue+"/resumen", url.Values{"accion": {"pedir"}}), http.StatusSeeOther)
	if b := body(e.get(t, issue)); !strings.Contains(b, "Pediste un resumen") {
		t.Fatalf("la petición se ve: %.600s", b)
	}
	expect(t, e.cpost(t, issue+"/resumen", url.Values{"accion": {"retirar"}}), http.StatusSeeOther)
	if b := body(e.get(t, issue)); strings.Contains(b, "Pediste un resumen") {
		t.Fatal("la petición se retiró")
	}
	expect(t, e.cpost(t, "/equipo/jig/issues/99/resumen", url.Values{"accion": {"pedir"}}), http.StatusNotFound)
}
