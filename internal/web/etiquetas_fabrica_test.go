package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// Las etiquetas de fábrica se guardan en español; quien lee en inglés las ve en inglés y los enlaces siguen con el nombre guardado.
func TestEtiquetasDeFabricaEnElIdiomaDeQuienMira(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	publicJig(t, e)
	expect(t, e.get(t, "/equipo/jig/etiquetas"), http.StatusOK) // la organización recibe su juego de etiquetas
	var labels []string
	for _, name := range []string{"buen primer cambio", "apto para agentes", "documentación", "no se hace"} {
		var id string
		if err := e.pool(t).QueryRow(context.Background(), `SELECT id::text FROM labels WHERE name = $1 LIMIT 1`, name).Scan(&id); err != nil {
			t.Fatalf("la etiqueta %q: %v", name, err)
		}
		labels = append(labels, id)
	}
	get := func(lang, path string) string {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		r.Header.Set("Accept-Language", lang)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return expect(t, w, http.StatusOK)
	}
	// Sin issues todavía, estas dos páginas nombran la etiqueta en una frase.
	for _, path := range []string{"/equipo/jig/contribuir", "/para-empezar"} {
		if en := get("en", path); !strings.Contains(en, "good first issue") || strings.Contains(en, "“buen primer cambio”") {
			t.Errorf("%s en inglés: la etiqueta sale en español", path)
		}
	}
	expect(t, e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"Corregir una tilde"}, "body": {"Detalle."}, "etiqueta": labels}), http.StatusSeeOther)
	for _, path := range []string{"/equipo/jig/issues", "/equipo/jig/issues/1", "/equipo/jig/issues/tablero", "/equipo/jig/etiquetas"} {
		en, es := get("en", path), get("es", path)
		for _, want := range []string{"good first issue", "agent ready", "documentation", "wontfix"} {
			if !strings.Contains(en, want) {
				t.Errorf("%s en inglés: falta %q", path, want)
			}
		}
		for _, stored := range []string{"<span>buen primer cambio</span>", "<span>apto para agentes</span>", "<span>documentación</span>", "<span>no se hace</span>"} {
			if strings.Contains(en, stored) {
				t.Errorf("%s en inglés: se ve %q", path, stored)
			}
		}
		if !strings.Contains(es, "buen primer cambio") || strings.Contains(es, "good first issue") {
			t.Errorf("%s en español: la etiqueta no sale con su nombre", path)
		}
	}
	// La búsqueda las encuentra también por el nombre en inglés, y la casilla y la API siguen con lo de antes.
	for _, q := range []string{`label:"good first issue"`, `etiqueta:"Agent Ready"`, `label:"good first issue",bug`, `label:documentation label:wontfix`, `is:open label:"good first issue" label:"agent ready"`} {
		for _, path := range []string{"/equipo/jig/issues?q=", "/issues?q="} {
			if !strings.Contains(get("en", path+url.QueryEscape(q)), "Corregir una tilde") {
				t.Errorf("%s%s: no sale el issue", path, q)
			}
		}
	}
	if strings.Contains(get("en", "/equipo/jig/issues?q="+url.QueryEscape(`-label:"good first issue"`)), "Corregir una tilde") {
		t.Error("-label: con el nombre en inglés no lo quita")
	}
	// La casilla enseña el nombre que se ve en la etiqueta que se pulsó.
	box := get("en", "/equipo/jig/issues?q="+url.QueryEscape(`etiqueta:"buen primer cambio" -etiqueta:mejora,pregunta`))
	if !strings.Contains(box, `value="label:&#34;good first issue&#34; -label:enhancement -label:question"`) {
		t.Error("la casilla en inglés no enseña las etiquetas de fábrica en inglés")
	}
	// Los enlaces filtran por el nombre guardado.
	if list := get("en", "/equipo/jig/issues"); !strings.Contains(list, "buen+primer+cambio") {
		t.Error("el enlace de la etiqueta ya no filtra por su nombre guardado")
	}
}
