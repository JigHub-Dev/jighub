package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Un nulo o un byte que no es UTF-8 responde 400 en la dirección y en un formulario, sin redirigir ni romper nada.
func TestTextoQueNoSeGuarda(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, path := range []string{"/equipo/jig/issues?q=a%00b", "/equipo/jig/issues?q=%ff", "/equipo/jig%00/issues"} {
		if w := e.get(t, path); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "carácter nulo") {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	for tipo, cuerpo := range map[string]string{
		"application/x-www-form-urlencoded": "titulo=a%00b&cuerpo=x",
		"multipart/form-data; boundary=x":   "--x\r\nContent-Disposition: form-data; name=\"titulo\"\r\n\r\na\x00b\r\n--x--\r\n",
	} {
		for _, htmx := range []bool{false, true} {
			r := httptest.NewRequest(http.MethodPost, "http://localhost:8080/equipo/jig/issues", strings.NewReader(cuerpo))
			r.Header.Set("Content-Type", tipo)
			r.Header.Set("Origin", "http://localhost:8080")
			r.Header.Set("Accept", "text/html")
			if htmx {
				r.Header.Set("HX-Request", "true")
			}
			r.AddCookie(e.cookie)
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			if w.Code != http.StatusBadRequest || w.Header().Get("Location") != "" || !strings.Contains(w.Body.String(), "No se puede enviar ese texto") ||
				htmx && w.Header().Get("X-Jighub-Aviso") == "" {
				t.Errorf("%s (htmx %v): %d %q", tipo, htmx, w.Code, w.Header())
			}
		}
	}
}

// El mismo criterio para lo que la pantalla manda en JSON: un comentario, publicado o pendiente, con un nulo en el texto o
// en la ruta es un 400 y no un «No se pudo guardar».
func TestComentarioConNuloPorJSON(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	for _, c := range []string{
		`{"body":"a\u0000b"}`,
		`{"body":"a\u0000b","path":"a.go","line":1,"side":"new","pending":true}`,
		`{"body":"hola","path":"a\u0000.go"}`,
	} {
		w := e.post(t, "/equipo/jig/cambio/2/comentarios", nil, map[string]string{"json": c})
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "carácter nulo") {
			t.Errorf("%s: %d %s", c, w.Code, w.Body.String())
		}
	}
}
