package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Horario, troncos, uso y topes, cada uno por su ruta.
func TestAgenteCuenta(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, "/hours"):
			_, _ = w.Write([]byte(`{"agent":"bot","timezone":"Europe/Madrid","days":["monday"],"from":"09:00","to":"18:00","can_work_now":false}`))
		case strings.HasSuffix(r.URL.Path, "/trunks"):
			_, _ = w.Write([]byte(`{"agent":"bot","all":false,"trunks":["principal"]}`))
		case strings.HasSuffix(r.URL.Path, "/usage"):
			_, _ = w.Write([]byte(`{"days":7,"since":"2026-12-16","data":[{"kind":"token","name":"ci","requests":5}]}`))
		default:
			_, _ = w.Write([]byte(`{"per_hour":4,"max_files":0,"last_hour":4,"stopped":true,"reason":"Tope por hora"}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden      []string
		pide, sale string
	}{
		{[]string{"agente", "horario", "@bot"}, "GET /api/v1/agents/bot/hours", "bot: lunes, de 09:00 a 18:00 (Europe/Madrid).\nAhora no puede entrar cambios."},
		{[]string{"agente", "troncos", "bot"}, "GET /api/v1/agents/bot/trunks", "principal"},
		{[]string{"agente", "uso", "bot", "--dias", "7"}, "GET /api/v1/agents/bot/usage?days=7", "token ci: 5 peticiones"},
		{[]string{"mis-topes"}, "GET /api/v1/user/limits", "Frenado: Tope por hora"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	vista = ""
	if code, _, _ := correr(dir, "agente", "horario", ".."); code != salidaUso || vista != "" {
		t.Errorf("nombre raro: %d %q", code, vista)
	}
}
