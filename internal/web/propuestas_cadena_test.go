package web_test

import (
	"net/http"
	"net/url"
	"path"
	"strings"
	"testing"
)

// El formulario abre una encima de otra y las dos páginas enseñan la cadena.
func TestPropuestaEncadenadaEnLaWeb(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	open := func(title, file, on string) string {
		t.Helper()
		w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {title}, "modo": {"archivo"}, "sobre": {on},
			"ruta": {file, "", ""}, "contenido": {"x\n", "", ""}, "eol": {"", "", ""}})
		if w.Code != http.StatusSeeOther {
			t.Fatalf("proponer %s: %d %s", title, w.Code, w.Body.String())
		}
		return path.Base(w.Header().Get("Location"))
	}
	low := open("Abajo", "docs/abajo.md", "")
	if form := e.get(t, "/equipo/jig/propuestas/nueva?sobre="+low).Body.String(); !strings.Contains(form, `name="sobre" value="`+low+`"`) {
		t.Fatal("el formulario no trae sobre cuál")
	}
	high := open("Arriba", "docs/arriba.md", low)
	page := e.get(t, "/equipo/jig/propuestas/"+high).Body.String()
	for _, want := range []string{"Cadena, de abajo arriba", "Va encima de #" + low} {
		if !strings.Contains(page, want) {
			t.Errorf("la de arriba: falta %q", want)
		}
	}
	if !strings.Contains(e.get(t, "/equipo/jig/propuestas/"+low).Body.String(), "/equipo/jig/propuestas/"+high+`"`) {
		t.Error("la de abajo no enlaza la de encima")
	}
}
