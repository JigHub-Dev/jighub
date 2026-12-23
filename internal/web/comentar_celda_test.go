package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func (e *env) comentaJSON(t *testing.T, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://localhost:8080"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("Origin", "http://localhost:8080")
	if e.cookie != nil {
		r.AddCookie(e.cookie)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestComentarUnaCeldaDeUnCambio(t *testing.T) {
	e := newVisoresEnv(t, map[string][]byte{
		"datos/t.csv": []byte("id,nombre\n1,pan\n2,<b>sal</b>\n"),
		"a.go":        []byte("package a\n"),
	})
	const post = "/equipo/jig/cambio/1/comentarios"
	const lista = "/equipo/jig/cambio/1/comentarios.json"

	expect(t, e.comentaJSON(t, post, `{"body":"revisa la sal","path":"datos/t.csv","side":"new","cell":2}`), 201, `"cell":2`, `"line":3`)
	expect(t, e.get(t, lista), 200, "revisa la sal", `"cell":2`)
	// El texto de la fila se guarda como contexto y sale escapado.
	w := e.get(t, "/equipo/jig/cambio/1")
	expect(t, w, 200, "fila 2")
	mustNotContain(t, "la conversación", w.Body.String(), "<b>sal</b>")

	for _, body := range []string{
		`{"body":"x","path":"datos/t.csv","side":"new","cell":3}`,           // no hay tercera fila
		`{"body":"x","path":"datos/t.csv","side":"old","cell":1}`,           // antes de @1 no había nada
		`{"body":"x","path":"a.go","side":"new","cell":1}`,                  // no se compara por celdas
		`{"body":"x","path":"otro.csv","side":"new","cell":1}`,              // no está en el cambio
		`{"body":"x","path":"datos/t.csv","side":"new","cell":1,"line":2}`,  // o celda o línea
		`{"body":"x","side":"new","cell":1}`,                                // sin archivo
		`{"body":"x","path":"datos/t.csv","side":"new","cell":-1,"line":0}`, // número imposible
	} {
		expect(t, e.comentaJSON(t, post, body), 422)
	}

	// Sin acceso, no.
	e.cookie = nil
	if w := e.comentaJSON(t, post, `{"body":"colado","path":"datos/t.csv","side":"new","cell":1}`); w.Code == http.StatusCreated {
		t.Fatalf("sin sesión se comentó: %d %s", w.Code, w.Body)
	}
	mustNotContain(t, "los hilos", e.get(t, lista).Body.String(), "colado")
}
