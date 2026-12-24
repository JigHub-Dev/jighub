package web_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Recargar una página pintada por un formulario lleva a la página del formulario, sin ejecutar nada; los programas siguen
// recibiendo 405.
func TestRecargarUnFormulario(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	pide := func(path, accept, referer string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, origin+path, nil)
		r.Header.Set("Accept", accept)
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		r.AddCookie(e.cookie)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	for _, c := range []struct{ path, referer, want string }{
		{"/avisos/leidos", "", "/avisos"},
		{"/avisos/leidos", origin + "/avisos?ver=todos", "/avisos?ver=todos"},
		{"/avisos/leidos", "https://otra.test/avisos?ver=todos", "/avisos"},
		{"/avisos/leidos", origin + "//otra.test/x", "/avisos"},
		{"/avisos/leidos", origin + "/", "/avisos"},
		// Las que devuelven a la persona a donde iba darían vueltas.
		{"/avisos/leidos", origin + "/ajustes/confirmar?volver=%2Favisos%2Fleidos", "/avisos"},
		{"/avisos/leidos", origin + "/entrar", "/avisos"},
		{"/avisos/leidos", origin + "/avisos/leidos", "/avisos"},
		{"/equipo/jig/cambio/1/comentarios", "", "/equipo/jig/cambio/1"},
		// Un comodín de GET recoge esta dirección, pero no es su página.
		{"/equipo/jig/issues/lote", "", "/equipo/jig/issues"},
		// Lo mismo exista el proyecto o no: la página de destino es la que decide qué se ve.
		{"/equipo/no-existe/cambio/1/comentarios", "", "/equipo/no-existe/cambio/1"},
		{"/equipo/tableros/1/cerrar", "", "/equipo/tableros/1"},
		// Los envíos de archivo con algo por corregir se quedan en una dirección que la pantalla recoge con la ruta vacía.
		{"/equipo/jig/editar", origin + "/equipo/jig/editar/README.md", "/equipo/jig/editar/README.md"},
		{"/equipo/jig/eliminar", origin + "/equipo/jig/eliminar/README.md", "/equipo/jig/eliminar/README.md"},
		{"/equipo/jig/mover", origin + "/equipo/jig/mover/README.md", "/equipo/jig/mover/README.md"},
		{"/equipo/jig/duplicar", origin + "/equipo/jig/duplicar/README.md", "/equipo/jig/duplicar/README.md"},
		{"/equipo/jig/eliminar", "", "/equipo/jig"},
	} {
		w := pide(c.path, "text/html", c.referer)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != c.want {
			t.Errorf("%s desde %q: %d %q (se esperaba %q)", c.path, c.referer, w.Code, w.Header().Get("Location"), c.want)
		}
	}
	if w := pide("/avisos/leidos", "application/json", ""); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("sin pedir HTML sigue siendo 405: %d", w.Code)
	}
	if w := pide("/oauth/token", "text/html", ""); w.Code != http.StatusMethodNotAllowed {
		t.Errorf("las de programas siguen en 405: %d", w.Code)
	}
	if w := pide("/equipo/jig/no-hay-nada", "text/html", ""); w.Code != http.StatusNotFound {
		t.Errorf("lo que no existe sigue en 404: %d", w.Code)
	}

	// Volver de «Confirma que eres tú» a una dirección de formulario acaba en una página.
	const confirma = "/ajustes/confirmar?volver=%2Fajustes%2Ftokens%2Fx%2Frotar"
	w := pide("/ajustes/tokens/x/rotar", "text/html", origin+confirma)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/ajustes/tokens" {
		t.Errorf("tras confirmar: %d %q", w.Code, w.Header().Get("Location"))
	}
}
