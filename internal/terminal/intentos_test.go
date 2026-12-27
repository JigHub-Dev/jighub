package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «jh intentado» manda las rutas, el tema, el tronco y el tope, y enseña el motivo sin los códigos de control de quien lo escribió.
func TestIntentado(t *testing.T) {
	var asked string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"attempts":[{"kind":"rejected","ref":"#7","title":"autoría en memoria","reason":"Se cerró sin unir.\u001b[2J","author":"ana","date":"2026-12-19T17:40:00Z","paths":["a.go"],"url":"/o/p/propuestas/7"}]}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "intentado", "o/p", "a.go", "b.go", "--tema", "memoria", "--tronco", "v1", "--limite", "5")
	if code != 0 {
		t.Fatal(code, errs)
	}
	if want := "GET /api/v1/projects/o/p/attempts?limit=5&path=a.go&path=b.go&q=memoria&trunk=v1"; asked != want {
		t.Errorf("pidió %s", asked)
	}
	for _, text := range []string{"Propuesta cerrada sin unir  #7", "autoría en memoria", "  | Se cerró sin unir.", "en a.go"} {
		if !strings.Contains(out, text) {
			t.Errorf("falta %q en %q", text, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("salió un código de control: %q", out)
	}
	if code, out, _ := correr(dir, "intentado", "o/p", "--json"); code != 0 || !strings.Contains(out, `"kind"`) || asked != "GET /api/v1/projects/o/p/attempts" {
		t.Errorf("--json: %d %q %s", code, out, asked)
	}
}
