package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

const loteLista = "/equipo/jig/propuestas/1/sugerencias"

// loteEnv es «jig» privado con una propuesta y una sugerencia abierta, y las casillas que manda «Aplicar varias».
func loteEnv(t *testing.T) (e *env, picked []string) {
	t.Helper()
	e = newEnv(t)
	e.login(t)
	privadoConOtro(t, e)
	w := e.postForm(t, "/equipo/jig/propuestas", url.Values{"titulo": {"Una guía"}, "modo": {"archivo"}, "ruta": {"docs/guia.md", "", ""}, "contenido": {"uno\ndos\n", "", ""}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("crear: %d", w.Code)
	}
	w = e.postForm(t, "/equipo/jig/propuestas/1/comentarios", url.Values{"body": {"```suggestion\nsugerencia-reservada\n```\n"}, "path": {"docs/guia.md"}, "side": {"new"}, "line": {"1"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("comentar: %d %s", w.Code, body(w))
	}
	for _, m := range regexp.MustCompile(`name="s" value="([0-9a-f-]{36}:[0-9]+)"`).FindAllStringSubmatch(e.get(t, loteLista).Body.String(), -1) {
		picked = append(picked, m[1])
	}
	if len(picked) != 1 {
		t.Fatalf("la lista: %v", picked)
	}
	return e, picked
}

// loteIntenta abre la lista y la envía, en la propuesta y sobre un cambio, sin que salga el texto propuesto.
func loteIntenta(t *testing.T, who *env, picked []string, want int) {
	t.Helper()
	for _, path := range []string{loteLista, loteLista + "?s=" + url.QueryEscape(picked[0])} {
		if w := who.get(t, path); w.Code != want || strings.Contains(w.Body.String(), "sugerencia-reservada") {
			t.Errorf("GET %s: %d", path, w.Code)
		}
	}
	for _, path := range []string{loteLista, "/equipo/jig/cambio/2/sugerencias"} {
		w := who.postForm(t, path, url.Values{"s": picked, "version": {"1"}})
		if strings.Contains(w.Body.String(), "sugerencia-reservada") || want == http.StatusNotFound && w.Code != want {
			t.Errorf("POST %s: %d", path, w.Code)
		}
	}
}

func loteSinAplicar(t *testing.T, e *env) {
	t.Helper()
	if b := e.get(t, "/equipo/jig/propuestas/1/versiones").Body.String(); strings.Contains(b, "Versión 2") {
		t.Error("se aplicó una sugerencia")
	}
}

func TestLoteDeSugerenciasConAccesoAOtroProyecto(t *testing.T) {
	e, picked := loteEnv(t)
	bea, _ := e.conRol(t, "bea", "otro", "maintainer")
	loteIntenta(t, bea, picked, http.StatusNotFound)
	loteSinAplicar(t, e)
}

func TestLoteDeSugerenciasQuienSoloLee(t *testing.T) {
	e, picked := loteEnv(t)
	luis, _ := e.conRol(t, "luis", "jig", "reader")
	// Lee la propuesta, pero sin casilla del lote.
	if b := expect(t, luis.get(t, "/equipo/jig/propuestas/1"), 200); strings.Contains(b, `form="lote-sugerencias"`) {
		t.Error("quien solo lee no tiene «Añadir al lote»")
	}
	loteIntenta(t, luis, picked, http.StatusSeeOther) // deny: vuelve con «no puedes»
	loteSinAplicar(t, e)
}

// La lista se abrió con acceso; el envío llega sin él.
func TestLoteDeSugerenciasTrasPerderElAcceso(t *testing.T) {
	e, picked := loteEnv(t)
	cata, u := e.conRol(t, "cata", "jig", "contributor")
	expect(t, cata.get(t, loteLista), 200, "sugerencia-reservada")
	e.sql(t, `UPDATE project_roles SET role = 'reader' WHERE user_id = $1`, u.ID)
	loteIntenta(t, cata, picked, http.StatusSeeOther)
	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, u.ID)
	loteIntenta(t, cata, picked, http.StatusNotFound)
	loteSinAplicar(t, e)
}
