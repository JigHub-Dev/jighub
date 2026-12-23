package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestInstalacionCuotas(t *testing.T) {
	var vista, cuerpo string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		vista, cuerpo = r.Method+" "+r.URL.RequestURI(), string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"org":"acme","plan":"gratis","enforced":true,"plans":["gratis","equipo"],"resources":[{"resource":"projects","used":4,"limit":9,"plan_limit":3,"override":{"value":9,"note":"piloto"}},{"resource":"agents","used":1,"limit":null,"plan_limit":null}]}`)
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "instalacion", "cuotas", "acme")
	if code != salidaBien || vista != "GET /api/v1/instance/organizations/acme/quotas" || !strings.Contains(out, "projects: 4 de 9 (excepción; el plan da 3): piloto") || !strings.Contains(out, "agents: 1 de sin límite") {
		t.Errorf("ver: %d %q %q %s", code, vista, out, errs)
	}
	code, _, errs = correr(conSesion(t, srv.URL), "instalacion", "cuotas", "poner", "acme", "runs_month", "ilimitado", "--nota", "piloto")
	if code != salidaBien || vista != "PUT /api/v1/instance/organizations/acme/quotas/runs_month" || !strings.Contains(cuerpo, `"unlimited":true`) || !strings.Contains(cuerpo, `"note":"piloto"`) {
		t.Errorf("poner: %d %q %q %s", code, vista, cuerpo, errs)
	}
	code, _, errs = correr(conSesion(t, srv.URL), "instalacion", "cuotas", "quitar", "acme", "projects")
	if code != salidaBien || vista != "DELETE /api/v1/instance/organizations/acme/quotas/projects" {
		t.Errorf("quitar: %d %q %s", code, vista, errs)
	}
	code, _, errs = correr(conSesion(t, srv.URL), "instalacion", "cuotas", "plan", "acme", "equipo")
	if code != salidaBien || vista != "PUT /api/v1/instance/organizations/acme/plan" || !strings.Contains(cuerpo, `"plan":"equipo"`) {
		t.Errorf("plan: %d %q %q %s", code, vista, cuerpo, errs)
	}
	if code, _, _ = correr(conSesion(t, srv.URL), "instalacion", "cuotas", "poner", "acme", "projects", "muchos"); code != salidaUso {
		t.Errorf("límite que no es un número: %d", code)
	}
}
