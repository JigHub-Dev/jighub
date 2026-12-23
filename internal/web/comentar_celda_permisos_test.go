package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const (
	celdaPost  = "/equipo/jig/cambio/1/comentarios"
	celdaLista = "/equipo/jig/cambio/1/comentarios.json"
	celdaCuerp = `{"body":"colado","path":"datos/t.csv","side":"new","cell":1}`
)

func celdaEnv(t *testing.T) *env {
	t.Helper()
	e := newVisoresEnv(t, map[string][]byte{"datos/t.csv": []byte("id,nombre\n1,pan-reservado\n")})
	privadoConOtro(t, e)
	return e
}

func TestComentarCeldaConAccesoAOtroProyecto(t *testing.T) {
	e := celdaEnv(t)
	expect(t, e.comentaJSON(t, celdaPost, `{"body":"de la dueña","path":"datos/t.csv","side":"new","cell":1}`), 201, `"cell":1`)
	bea, _ := e.conRol(t, "bea", "otro", "maintainer")
	for what, w := range map[string]*httptest.ResponseRecorder{
		"comentar": bea.comentaJSON(t, celdaPost, celdaCuerp),
		"leer":     bea.get(t, celdaLista),
	} {
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", what, w.Code)
		}
	}
	if got := bea.get(t, celdaLista).Body.String(); strings.Contains(got, "pan-reservado") || strings.Contains(got, "de la dueña") {
		t.Errorf("revela: %s", got)
	}
	mustNotContain(t, "los hilos", e.get(t, celdaLista).Body.String(), "colado")
}

// Comentar es de quien lee (project.comment pide el rol de lector).
func TestComentarCeldaQuienSoloLeePuede(t *testing.T) {
	e := celdaEnv(t)
	luis, _ := e.conRol(t, "luis", "jig", "reader")
	expect(t, luis.comentaJSON(t, celdaPost, `{"body":"la leo","path":"datos/t.csv","side":"new","cell":1}`), 201, `"cell":1`)
}

// Un borrador de la revisión por lotes, guardado con acceso, no se envía ni se lee después de perderlo.
func TestComentarCeldaTrasPerderElAcceso(t *testing.T) {
	e := celdaEnv(t)
	cata, u := e.conRol(t, "cata", "jig", "reader")
	expect(t, cata.comentaJSON(t, celdaPost, `{"body":"borrador-de-cata","path":"datos/t.csv","side":"new","cell":1,"pending":true}`), 201)
	e.sql(t, `DELETE FROM project_roles WHERE user_id = $1`, u.ID)

	if w := cata.comentaJSON(t, celdaPost, celdaCuerp); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "pan-reservado") {
		t.Errorf("comentar: %d %s", w.Code, w.Body.String())
	}
	if w := cata.postForm(t, "/equipo/jig/cambio/1/revision/lote/enviar", url.Values{"estado": {"comment"}}); w.Code != http.StatusNotFound {
		t.Errorf("enviar el lote: %d", w.Code)
	}
	if w := cata.get(t, celdaLista); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "pan-reservado") {
		t.Errorf("leer: %d %s", w.Code, w.Body.String())
	}
	mustNotContain(t, "los hilos", e.get(t, celdaLista).Body.String(), "colado", "borrador-de-cata")
}
