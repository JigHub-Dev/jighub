package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «archivo ver --si-cambio-desde» no repite un archivo que es el mismo.
func TestArchivoVerNoRepiteLoQueNoCambio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		hash := "abc"
		if r.URL.Query().Get("ref") == "3" {
			hash = "vieja"
		}
		_, _ = io.WriteString(w, `{"path":"a.go","tx":9,"kind":"file","hash":"`+hash+`","encoding":"utf-8","content":"hola\n"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "archivo", "ver", "o/p", "a.go", "--si-cambio-desde", "@7")
	if code != 0 || out != "" || !strings.Contains(errs, "Sin cambios desde @7") {
		t.Errorf("igual: %d %q %q", code, out, errs)
	}
	code, out, errs = correr(dir, "archivo", "ver", "o/p", "a.go", "--si-cambio-desde", "3")
	if code != 0 || out != "hola\n" {
		t.Errorf("cambiado: %d %q %q", code, out, errs)
	}
	code, out, _ = correr(dir, "archivo", "ver", "o/p", "a.go", "--si-cambio-desde", "7", "--json")
	if code != 0 || !strings.Contains(out, `"unchanged": true`) || strings.Contains(out, "hola") {
		t.Errorf("json: %d %q", code, out)
	}
	if code, _, _ := correr(dir, "archivo", "ver", "o/p", "a.go", "b.go", "--si-cambio-desde", "7"); code != salidaUso {
		t.Errorf("con varios: %d", code)
	}
}
