package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Aplicaciones, envío a git y envío de la auditoría, cada uno por su ruta y método.
func TestIntegraciones(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method != http.MethodGet:
			w.WriteHeader(http.StatusNoContent)
		case r.URL.Path == "/api/v1/apps":
			_, _ = w.Write([]byte(`{"data":[{"client_id":"bot-ci","name":"CI","category":"ci"}]}`))
		case r.URL.Path == "/api/v1/apps/bot-ci":
			_, _ = w.Write([]byte(`{"client_id":"bot-ci","name":"CI","scopes":[{"scope":"project.checks","label":"Publicar comprobaciones"}]}`))
		case strings.HasSuffix(r.URL.Path, "/usage"):
			_, _ = w.Write([]byte(`{"days":30,"since":"2026-11-23","users":2,"requests":9}`))
		case strings.HasSuffix(r.URL.Path, "/apps"):
			_, _ = w.Write([]byte(`{"data":[{"client_id":"bot-ci","name":"CI","installed":true,"all_projects":true,"scopes":["project.read"]}]}`))
		case strings.HasSuffix(r.URL.Path, "/push-mirror"):
			_, _ = w.Write([]byte(`{"configured":true,"url":"https://ejemplo.com/r.git","branch":"main","status":"paused","reason":"Rechazado"}`))
		default:
			_, _ = w.Write([]byte(`{"data":[{"name":"siem","kind":"http","state":"active","pending":3}]}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden      []string
		pide, sale string
	}{
		{[]string{"aplicaciones", "--buscar", "ci"}, "GET /api/v1/apps?q=ci", "bot-ci  CI  ci"},
		{[]string{"aplicacion", "ver", "bot-ci"}, "GET /api/v1/apps/bot-ci", "project.checks"},
		{[]string{"aplicacion", "uso", "bot-ci"}, "GET /api/v1/apps/bot-ci/usage", "2 personas, 9 peticiones"},
		{[]string{"aplicaciones-mias"}, "GET /api/v1/user/apps", "todos los proyectos"},
		{[]string{"aplicaciones-de", "o"}, "GET /api/v1/orgs/o/apps", "activa"},
		{[]string{"envio-git", "ver", "o/p"}, "GET /api/v1/projects/o/p/push-mirror", "parado: Rechazado"},
		{[]string{"envio-git", "reintentar", "o/p"}, "POST /api/v1/projects/o/p/push-mirror/retry", "Pedido el envío."},
		{[]string{"envio-git", "apagar", "o/p"}, "DELETE /api/v1/projects/o/p/push-mirror", "Envío apagado."},
		{[]string{"organizacion", "envios-auditoria", "o"}, "GET /api/v1/orgs/o/audit-streams", "pendientes 3"},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	vista = ""
	for _, orden := range [][]string{{"aplicacion", "ver", ".."}, {"envio-git", "ver", "o"}, {"aplicaciones-de", "a/b"}} {
		if code, _, _ := correr(dir, orden...); code != salidaUso || vista != "" {
			t.Errorf("%v: %d %q", orden, code, vista)
		}
	}
}
