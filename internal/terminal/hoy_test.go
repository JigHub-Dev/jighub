package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «hoy» y «preguntas» solo leen, y lo que viene de otros sale sin órdenes para la terminal.
func TestHoyYPreguntas(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vistas = append(vistas, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/today") {
			_, _ = w.Write([]byte(`{"changes":3,"agents":[{"agent":"bot","changes":3,"reverted":1,"projects":["o/p"]}],
				"reverts":[{"project":"o/p","tx":9,"reverted_tx":7,"agent":"bot"}],
				"questions":[{"project":"o/p","agent":"bot","question":"¿Cuál?\u001b[2J","blocked":true,"url":"https://x/o/p/preguntas#p-9"}],"pending":[{"kind":"reply","count":2}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"agent":"bot","question":"¿Cuál?","options":["a","b"],"state":"waiting","url":"https://x/preguntas#p-1"}],"next_cursor":null}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "hoy")
	if code != salidaBien {
		t.Fatalf("hoy: %d %s", code, errs)
	}
	sinOrdenes(t, "hoy", out)
	for _, want := range []string{"24 horas: 3", "@9 deshizo @7", "el agente está parado", "https://x/o/p/preguntas#p-9", "Avisos sin ver: 2"} {
		if !strings.Contains(out, want) {
			t.Errorf("hoy sin %q:\n%s", want, out)
		}
	}
	code, out, errs = correr(dir, "preguntas", "o/p", "--agente", "bot")
	if code != salidaBien {
		t.Fatalf("preguntas: %d %s", code, errs)
	}
	for _, want := range []string{"Opciones: a | b", "Responde en https://x/preguntas#p-1"} {
		if !strings.Contains(out, want) {
			t.Errorf("preguntas sin %q:\n%s", want, out)
		}
	}
	if got := strings.Join(vistas, " ; "); got != "GET /api/v1/user/today ; GET /api/v1/projects/o/p/questions?agent=bot" {
		t.Errorf("pidió %q", got)
	}
}
