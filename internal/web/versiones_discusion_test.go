package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// La discusión de una versión y sus reacciones: quién abre y reacciona, nunca en un borrador, una por versión y sin nombrar lo
// que quien mira no puede ver.

const openButton = "Abrir discusión de esta versión"

const linkedDiscussions = `SELECT count(*) FROM discussions WHERE release_id IS NOT NULL`

func TestDiscusionDeUnaVersion(t *testing.T) {
	m := newModEnv(t)
	const base = "/equipo/jig/versiones"
	const open = base + "/v1/discusion"

	// Un borrador no tiene discusión, ni con la casilla ni pidiéndola después.
	expect(t, m.owner.cpost(t, base, url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"borrador"}, "discusion": {"1"}}), http.StatusSeeOther)
	m.owner.cpost(t, open, url.Values{})
	if n := countRows(t, m.owner, linkedDiscussions); n != 0 {
		t.Fatalf("un borrador no abre discusión: %d", n)
	}
	expect(t, m.other.get(t, base+"/v1"), http.StatusNotFound)
	expect(t, m.other.cpost(t, open, url.Values{}), http.StatusSeeOther) // sin permiso: no llega a mirar el borrador
	expect(t, m.owner.cpost(t, base+"/v1/publicar", url.Values{}), http.StatusSeeOther)

	// Solo quien mantiene la abre: ni otra cuenta ni un agente con el rol más alto.
	for name, who := range map[string]*env{"beto": m.other, "agente": m.agent} {
		who.cpost(t, open, url.Values{})
		if n := countRows(t, who, linkedDiscussions); n != 0 {
			t.Fatalf("%s no abre la discusión de una versión", name)
		}
	}
	if b := body(m.other.get(t, base+"/v1")); strings.Contains(b, openButton) {
		t.Error("el botón es de quien mantiene")
	}
	expect(t, m.owner.get(t, base+"/v1"), http.StatusOK, openButton)

	// Se abre una vez, enlazada en las dos direcciones.
	w := m.owner.cpost(t, open, url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/discusiones/1" {
		t.Fatalf("abrir: %d %q", w.Code, w.Header().Get("Location"))
	}
	m.owner.cpost(t, open, url.Values{})
	if n := countRows(t, m.owner, linkedDiscussions); n != 1 {
		t.Fatalf("una discusión por versión: %d", n)
	}
	expect(t, m.other.get(t, "/equipo/jig/discusiones/1"), http.StatusOK, `href="`+base+`/v1"`)
	b := expect(t, m.other.get(t, base+"/v1"), http.StatusOK, `href="/equipo/jig/discusiones/1"`)
	if strings.Contains(b, openButton) {
		t.Error("ya tiene discusión")
	}

	// Oculta: la ficha solo la enlaza a quien modera, y no se abre otra.
	m.owner.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"ocultar"}})
	if b := body(m.other.get(t, base+"/v1")); strings.Contains(b, "/equipo/jig/discusiones/1") {
		t.Error("una discusión oculta no se enlaza")
	}
	b = expect(t, m.owner.get(t, base+"/v1"), http.StatusOK, "/equipo/jig/discusiones/1")
	if strings.Contains(b, openButton) {
		t.Error("la oculta sigue siendo la suya")
	}

	// La casilla al publicar.
	expect(t, m.owner.cpost(t, base, url.Values{"etiqueta": {"v2"}, "cambio": {"1"}, "accion": {"publicar"}, "discusion": {"1"}}), http.StatusSeeOther)
	if n := countRows(t, m.owner, linkedDiscussions); n != 2 {
		t.Fatalf("publicar con la casilla abre la discusión: %d", n)
	}

	// Con las discusiones apagadas no hay botón, enlace ni ruta.
	if _, err := m.owner.pool(t).Exec(context.Background(), `UPDATE projects SET discussions_on = false WHERE id = $1`, m.proj.ID); err != nil {
		t.Fatal(err)
	}
	b = body(m.owner.get(t, base+"/v2"))
	if strings.Contains(b, openButton) || strings.Contains(b, "/equipo/jig/discusiones/") {
		t.Error("apagadas: la ficha no habla de discusiones")
	}
	expect(t, m.owner.cpost(t, base+"/v2/discusion", url.Values{}), http.StatusNotFound)
}

func TestReaccionesDeUnaVersion(t *testing.T) {
	m := newModEnv(t)
	const base = "/equipo/jig/versiones"
	const react = base + "/v1/reaccion"
	const count = `SELECT count(*) FROM conv_reactions r JOIN conv_comments c ON c.id = r.comment_id WHERE c.subject_kind = 'release'`
	like := url.Values{"emoji": {"+1"}}

	expect(t, m.owner.cpost(t, base, url.Values{"etiqueta": {"v1"}, "cambio": {"1"}, "accion": {"borrador"}}), http.StatusSeeOther)
	expect(t, m.owner.cpost(t, react, like), http.StatusNotFound)
	expect(t, m.owner.cpost(t, base+"/v1/publicar", url.Values{}), http.StatusSeeOther)

	// Sin cuenta se leen, no se ponen.
	anon := &env{h: m.h}
	anon.cpost(t, react, like)
	if n := countRows(t, m.owner, count); n != 0 {
		t.Fatalf("sin cuenta no se reacciona: %d", n)
	}
	expect(t, m.other.cpost(t, react, like), http.StatusSeeOther)
	if n := countRows(t, m.owner, count); n != 1 {
		t.Fatalf("beto reaccionó: %d", n)
	}
	expect(t, anon.get(t, base+"/v1"), http.StatusOK, "Me gusta")
	expect(t, m.other.cpost(t, react, like), http.StatusSeeOther) // otra vez: la quita
	if n := countRows(t, m.owner, count); n != 0 {
		t.Fatalf("pulsar otra vez la quita: %d", n)
	}

	// Los límites de interacción del proyecto también la frenan.
	expect(t, m.owner.cpost(t, "/equipo/jig/moderacion/limite", url.Values{"tipo": {"miembros"}, "plazo": {"24h"}}), http.StatusSeeOther)
	m.other.cpost(t, react, like)
	if n := countRows(t, m.owner, count); n != 0 {
		t.Fatalf("con el límite, quien no es del proyecto no reacciona: %d", n)
	}
}
