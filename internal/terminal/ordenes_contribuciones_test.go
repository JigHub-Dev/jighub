package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestContribucionesDeLaOrganizacion(t *testing.T) {
	var pedidas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidas = append(pedidas, r.URL.RequestURI())
		if r.URL.Query().Get("format") == "csv" {
			_, _ = w.Write([]byte("account,kind\nana,person\n"))
			return
		}
		_, _ = w.Write([]byte(`{"totals":{"changes":2,"tokens":150},"accounts":[
			{"account":"ana","kind":"person","totals":{"changes":2},"projects":[{"project":"acme/web","counts":{"changes":2}}]},
			{"account":"bot","kind":"agent","responsible":"ana","totals":{"tokens":150},"projects":[]},
			{"account":"olga","kind":"person","totals":{},"projects":[]}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "organizacion", "contribuciones", "acme", "--dias", "30")
	for _, want := range []string{"En total: cambios: 2, tokens: 150", "@ana: cambios: 2", "  acme/web: cambios: 2", "@bot (agente de @ana): tokens: 150", "@olga: nada"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Fatalf("falta %q: %d %s %s", want, code, out, errs)
		}
	}
	if code, out, errs := correr(dir, "organizacion", "contribuciones", "acme", "--proyecto", "web", "--csv"); code != 0 || !strings.HasPrefix(out, "account,kind") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	want := []string{"/api/v1/orgs/acme/contributions?days=30", "/api/v1/orgs/acme/contributions?format=csv&project=web"}
	if strings.Join(pedidas, " ") != strings.Join(want, " ") {
		t.Errorf("pidió %v", pedidas)
	}
}
