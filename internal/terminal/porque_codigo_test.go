package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// El tramo de la ruta, el símbolo, el tronco y el @N llegan a la API, y de cada fuente sale su referencia y su enlace.
func TestPorQue(t *testing.T) {
	var asked string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Path + "?" + r.URL.RawQuery
		_, _ = io.WriteString(w, `{"path":"a.go","from_line":10,"to_line":20,"at":"@7","sources":[{"kind":"change","relation":"wrote_lines","ref":"@5",
			"title":"carga aparte","author":"ana","date":"2026-12-20T14:03:00Z","url":"/a/b/cambio/5"}],"partial":["doc"]}`)
	}))
	defer ts.Close()
	code, out, errs := correr(conSesion(t, ts.URL), "por-que", "a/b", "a.go:10-20", "--simbolo", "S.F", "--tronco", "v1", "--en", "@7")
	if code != 0 || asked != "/api/v1/projects/a/b/why?at=7&lines=10-20&path=a.go&symbol=S.F&trunk=v1" {
		t.Fatalf("%d %q %s", code, asked, errs)
	}
	for _, want := range []string{"a.go:10-20 en @7", "escribió las líneas  @5  carga aparte  ana  2026-12-20", "/a/b/cambio/5", "No se miró entero: doc."} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
}
