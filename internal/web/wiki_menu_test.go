package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Con una página «Barra lateral» y otra «Pie de página», las demás las enseñan; ellas no se enseñan a sí mismas.
func TestMenuYPieDeLaWiki(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for title, body := range map[string]string{"Inicio": "Hola.", "Barra lateral": "Ir a [[Inicio]].", "Pie de página": "Licencia libre."} {
		expect(t, e.cpost(t, "/equipo/jig/wiki", url.Values{"titulo": {title}, "texto": {body}}), http.StatusSeeOther)
	}
	expect(t, e.get(t, "/equipo/jig/wiki/inicio"), 200, "Menú de la wiki", "Licencia libre.")
	if b := expect(t, e.get(t, "/equipo/jig/wiki/barra-lateral"), 200); strings.Contains(b, "Menú de la wiki") {
		t.Error("el menú no se enseña sobre sí mismo")
	}
}
