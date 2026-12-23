package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// «organizacion trabajo» enseña quién hace qué y lo parado con su causa, sin órdenes para la terminal en lo ajeno.
func TestOrganizacionTrabajo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/orgs/acme/swarm/work" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"org":"acme","agents":[{"agent":"bot","stuck":true,"says":[{"project":"web","line":"sin clave\u001b[2J"}],` +
			`"doing":[{"project":"web","number":4,"title":"Uno\u001b[2J"}]}],"stopped":[{"project":"web","number":5,"title":"Dos","priority":"alta",` +
			`"reason":"bloqueado por otro issue abierto"}],"causes":[{"label":"bloqueados por otro issue","count":1}],` +
			`"projects":[{"project":"web","taken":1,"ready":0,"stopped":1,"queue_paused":{}}]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	code, out, errs := correr(dir, "organizacion", "trabajo", "acme")
	if code != salidaBien {
		t.Fatalf("%d %q %s", code, out, errs)
	}
	for _, quiero := range []string{"web: 1 tomadas, 0 libres, 1 paradas", "reparto pausado", "bot  (dice estar atascado)", "web#4 Uno", "1 bloqueados por otro issue", "web#5  [alta] Dos"} {
		if !strings.Contains(out, quiero) {
			t.Errorf("falta %q en %q", quiero, out)
		}
	}
	sinOrdenes(t, "organizacion trabajo", out)
}
