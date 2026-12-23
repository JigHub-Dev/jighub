package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «cola soltar --falta» manda el relevo y «cola intentos» lo enseña como tal.
func TestColaRelevo(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI()+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/queue/attempts") {
			_, _ = w.Write([]byte(`{"data":[{"attempt":1,"agent":"bot","outcome":"soltado","relay":true,"tried":"la mitad","remaining":"las pruebas\u001b[2J","where":"jig-07","why":"sin contexto","ended_at":"2026-12-22T09:00:00Z"}],"next_cursor":null}`))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "cola", "soltar", "o/p", "4", "--motivo", "sin contexto", "--intentado", "la mitad", "--falta", "las pruebas", "--donde", "jig-07")
	if code != salidaBien || !strings.Contains(out, "Relevo dejado") {
		t.Fatalf("soltar: %d %q %s", code, out, errs)
	}
	code, out, errs = correr(dir, "cola", "intentos", "o/p", "4")
	if code != salidaBien || !strings.Contains(out, "relevo") || !strings.Contains(out, "Falta: las pruebas") || !strings.Contains(out, "Iba en: jig-07") || strings.Contains(out, "\x1b") {
		t.Fatalf("intentos: %d %q %s", code, out, errs)
	}
	want := `POST /api/v1/projects/o/p/issues/4/queue/release {"agent":"","reason":"sin contexto","remaining":"las pruebas","tried":"la mitad","where":"jig-07"}`
	if len(vistas) == 0 || vistas[0] != want {
		t.Errorf("pidió: %v", vistas)
	}
}
