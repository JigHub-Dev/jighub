package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «agentes» dice qué hace cada uno, si está parado, qué pregunta espera y qué token vence, sin órdenes para la terminal.
func TestAgentesQueHacen(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"agents":[{"handle":"bot","responsible":"@ana","credentials":1,"halted_at":"2026-12-22T10:00:00Z","halt_reason":"de noche",
			"credentials_expire_at":"2020-01-01T00:00:00Z","organizations":[],"projects":[],"pending":{},
			"working":[{"project":"o/p","folder":"p-01","task":"login\u001b[2J","stalled":true}],
			"limits_reached":["Lleva 20 cambios en una hora"],"waiting_questions":[{"project":"o/p","id":"q1","blocked":true,"question":"¿Cuál?","url":"https://x/o/p/preguntas#p-q1"}]}],
			"incomplete":["las carpetas de o/q"]}`))
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "agentes")
	if code != salidaBien {
		t.Fatalf("agentes: %d %s", code, errs)
	}
	sinOrdenes(t, "agentes", out)
	for _, want := range []string{"parado (de noche)", "frenado: Lleva 20 cambios", "haciendo: o/p", "atascado", "(está parado)", "https://x/o/p/preguntas#p-q1", "un token vence", "las carpetas de o/q"} {
		if !strings.Contains(out, want) {
			t.Errorf("agentes sin %q:\n%s", want, out)
		}
	}
}
