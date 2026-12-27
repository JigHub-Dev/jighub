package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// A quien está bloqueado en un proyecto no se le ofrece el formulario que se le rechazaría: ve el mismo aviso al mirar.
func TestBloqueadoNoVeFormularios(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Un issue"}, "body": {"texto"}}), 303)
	form := `/equipo/jig/issues/1/comentarios"`
	expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, form)
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/bloqueos", url.Values{"cuenta": {"beto"}, "nota": {"ruido"}}), 303)
	b := expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, vbase.BlockedMessage)
	if strings.Contains(b, form) {
		t.Error("a quien está bloqueado se le sigue ofreciendo comentar")
	}
	expect(t, m.other.get(t, "/equipo/jig/issues/nuevo"), 303)
	// Quien no está bloqueado sigue viendo el formulario y ningún aviso.
	if b := expect(t, m.owner.get(t, "/equipo/jig/issues/1"), 200, form); strings.Contains(b, vbase.BlockedMessage) {
		t.Error("el aviso sale a quien no está bloqueado")
	}
}

// Con un límite de interacción, a quien se quedaría fuera no se le ofrece escribir: ve por qué, en vez de perder el texto al enviar.
func TestLimitadoNoVeFormularios(t *testing.T) {
	m := newModEnv(t)
	expect(t, m.other.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Un issue"}, "body": {"texto"}}), 303)
	expect(t, m.other.cpost(t, "/equipo/jig/issues/1/comentarios", url.Values{"body": {"un comentario"}}), 303)
	form := `/equipo/jig/issues/1/comentarios"`
	why := textos.ComunidadDominioReglaMiembros.En(idioma.ES)
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/limite", url.Values{"tipo": {"miembros"}, "plazo": {"24h"}}), 303)
	if b := expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, why); strings.Contains(b, form) || strings.Contains(b, "/borrar\"") {
		t.Error("a quien frena el límite se le sigue ofreciendo comentar o borrar")
	}
	if w := m.other.get(t, "/equipo/jig/issues/nuevo"); w.Code != 303 || w.Header().Get("Location") != "/equipo/jig/issues" {
		t.Errorf("el issue nuevo no se ofrece: %d %s", w.Code, w.Header().Get("Location"))
	}
	if b := expect(t, m.owner.get(t, "/equipo/jig/issues/1"), 200, form); strings.Contains(b, why) {
		t.Error("el aviso sale a quien mantiene")
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/limite/quitar", nil), 303)
	expect(t, m.other.get(t, "/equipo/jig/issues/1"), 200, form)

	// En inglés, la cola de quien modera no mezcla español, y un reporte resuelto con límite no dice «no hacía falta actuar».
	var comment, report string
	if err := m.pl.QueryRow(context.Background(), `SELECT id::text FROM conv_comments WHERE body = 'un comentario'`).Scan(&comment); err != nil {
		t.Fatal(err)
	}
	reported := m.owner.cpost(t, "/equipo/jig/comentarios/"+comment+"/reportar", url.Values{"motivo": {"spam"}})
	expect(t, reported, 303)
	// El gracias se lee en la ficha a la que se vuelve.
	next := httptest.NewRequest(http.MethodGet, origin+strings.Split(reported.Header().Get("Location"), "#")[0], nil)
	next.AddCookie(m.owner.cookie)
	for _, c := range reported.Result().Cookies() {
		next.AddCookie(c)
	}
	back := httptest.NewRecorder()
	m.h.ServeHTTP(back, next)
	expect(t, back, 200, "Gracias: lo recibe quien modera")
	if err := m.pl.QueryRow(context.Background(), `SELECT id::text FROM reports`).Scan(&report); err != nil {
		t.Fatal(err)
	}
	english := func() string {
		r := httptest.NewRequest(http.MethodGet, origin+"/equipo/jig/moderacion", nil)
		r.Header.Set("Accept-Language", "en")
		r.AddCookie(m.owner.cookie)
		w := httptest.NewRecorder()
		m.h.ServeHTTP(w, r)
		return expect(t, w, 200, "a comment on #1", "24 hours")
	}
	for _, es := range []string{"un comentario en", "24 horas", "Solo miembros", "No puede participar"} {
		if strings.Contains(english(), es) {
			t.Errorf("la moderación en inglés enseña %q", es)
		}
	}
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/"+report+"/resolver", url.Values{"resolucion": {"limite"}, "plazo": {"24h"}}), 303)
	expect(t, m.owner.get(t, "/equipo/jig/moderacion"), 200, textos.OrgDAccountLimited.En(idioma.ES))
}
