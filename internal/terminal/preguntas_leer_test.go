package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «preguntas» solo lee, y lo que viene de otros sale sin órdenes para la terminal.
func TestPreguntasSoloLee(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"agent":"bot","question":"¿Cuál?","options":["a","b"],"state":"waiting","url":"https://x/preguntas#p-1"}],"next_cursor":null}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "preguntas", "o/p", "--agente", "bot")
	if code != salidaBien {
		t.Fatalf("preguntas: %d %s", code, errs)
	}
	sinOrdenes(t, "preguntas", out)
	for _, want := range []string{"Opciones: a | b", "Responde en https://x/preguntas#p-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("preguntas sin %q:\n%s", want, out)
		}
	}
	if got := strings.Join(vistas, " ; "); got != "GET /api/v1/projects/o/p/questions?agent=bot" {
		t.Errorf("pidió %q", got)
	}
}
