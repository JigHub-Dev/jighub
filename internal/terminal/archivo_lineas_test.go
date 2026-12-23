package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestArchivoVerUnTramo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"kind":"file","encoding":"utf-8","content":"uno\ndos\ntres\ncuatro\n"}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "archivo", "ver", "o/p", "a.txt", "--lineas", "2-3")
	if code != 0 || !strings.Contains(out, "dos\ntres") || strings.Contains(out, "uno") || strings.Contains(out, "cuatro") {
		t.Fatalf("tramo: %d %q %s", code, out, errs)
	}
	if code, _, _ := correr(conSesion(t, srv.URL), "archivo", "ver", "o/p", "a.txt", "--lineas", "3-2"); code == 0 {
		t.Error("un tramo al revés debe fallar")
	}
}

// Un archivo que no cabe entero: el tramo lo corta el servidor.
func TestArchivoVerUnTramoDeUnoGrande(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("lines") != "41-42" {
			w.WriteHeader(http.StatusUnprocessableEntity)
			_, _ = io.WriteString(w, `{"error":{"code":"too_large","message":"El archivo pasa de 2 MiB."}}`)
			return
		}
		_, _ = io.WriteString(w, `{"kind":"file","encoding":"utf-8","content":"once\ndoce\n","from_line":41,"to_line":42,"total_lines":900}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "archivo", "ver", "o/p", "log.txt:41-42")
	if code != 0 || !strings.Contains(out, "once\ndoce") {
		t.Fatalf("tramo de un grande: %d %q %s", code, out, errs)
	}
}
