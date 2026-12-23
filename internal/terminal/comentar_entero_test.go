package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// --ruta sola comenta el archivo entero; las demás marcas de línea piden --linea.
func TestComentarUnArchivoEntero(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		vista = strings.TrimSpace(r.Method + " " + r.URL.RequestURI() + " " + string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"ab-1"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	base := "POST /api/v1/projects/o/p"
	for _, c := range []struct {
		args []string
		pide string
	}{
		{[]string{"propuesta", "comentar", "o/p", "3", "--ruta", "a.go", "--texto", "hola"}, base + `/proposals/3/comments {"body":"hola","path":"a.go"}`},
		{[]string{"cambio", "comentar", "o/p", "7", "--ruta", "a.go", "--texto", "hola"}, base + `/changes/7/comments {"body":"hola","path":"a.go"}`},
	} {
		if code, _, errs := correr(dir, c.args...); code != salidaBien || vista != c.pide {
			t.Errorf("%v: %d %q %s", c.args, code, vista, errs)
		}
	}
	for _, args := range [][]string{
		{"propuesta", "comentar", "o/p", "3", "--ruta", "a.go", "--viejo", "--texto", "hola"},
		{"propuesta", "comentar", "o/p", "3", "--ruta", "a.go", "--desde", "2", "--texto", "hola"},
		{"propuesta", "comentar", "o/p", "3", "--linea", "2", "--texto", "hola"},
	} {
		vista = ""
		if code, _, _ := correr(dir, args...); code == salidaBien || vista != "" {
			t.Errorf("%v: tenía que fallar sin llamar (%q)", args, vista)
		}
	}
}
