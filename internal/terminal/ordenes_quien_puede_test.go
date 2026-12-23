package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccesos(t *testing.T) {
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidas = append(pedidas, r.URL.RequestURI())
		if r.URL.Query().Get("format") == "csv" {
			_, _ = w.Write([]byte("seccion,cuenta\npermiso,ana\n"))
			return
		}
		_, _ = w.Write([]byte(`{"rows":[{"org":"acme","project":"web","account":"ana","kind":"person","role":"maintainer",
			"sources":[{"kind":"equipo","role":"maintainer","team":"plataforma","via_team":"movil"}]}],
			"pending":[],"credentials":[{"kind":"ci","name":"despliegue","account":"bot"}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "accesos", "organizacion", "acme", "--proyecto", "web")
	if code != 0 || !strings.Contains(out, "equipo plataforma maintainer [Mantenedor] (por movil)") || !strings.Contains(out, "sin uso anotado") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if code, out, errs := correr(dir, "accesos", "proyecto", "acme/web", "--csv"); code != 0 || !strings.HasPrefix(out, "seccion,cuenta") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if code, _, errs := correr(dir, "accesos", "mios", "--agente", "@bot"); code != 0 {
		t.Fatalf("%d %s", code, errs)
	}
	want := []string{"/api/v1/orgs/acme/access-report?project=web", "/api/v1/projects/acme/web/access-report?format=csv", "/api/v1/user/access-report?agent=bot"}
	if strings.Join(pedidas, " ") != strings.Join(want, " ") {
		t.Errorf("pidió %v", pedidas)
	}
}
