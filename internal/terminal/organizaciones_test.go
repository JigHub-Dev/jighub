package terminal

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Cada orden de organizaciones pide su ruta y enseña lo que importa.
func TestOrganizaciones(t *testing.T) {
	var vista string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		vista = r.Method + " " + r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/orgs":
			_, _ = w.Write([]byte(`{"data":[{"slug":"equipo","name":"El equipo","role":"owner"}]}`))
		case "/api/v1/orgs/equipo":
			_, _ = w.Write([]byte(`{"slug":"equipo","name":"El equipo","role":"owner","plan":{"name":"Libre","status":"active","enforced":true},"usage":{"storage_mb":{"used":12,"limit":null,"over_quota":false}},"discussions_project":"charla"}`))
		case "/api/v1/orgs/equipo/members":
			_, _ = w.Write([]byte(`{"data":[{"handle":"robot","kind":"agent","role":"contributor","display_name":"Robot"}]}`))
		case "/api/v1/orgs/equipo/outside-collaborators":
			_, _ = w.Write([]byte(`{"data":[{"handle":"eva","kind":"human","disabled":false,"access":[{"project":"web","role":"reader"}]}]}`))
		case "/api/v1/orgs/equipo/projects":
			_, _ = w.Write([]byte(`{"data":[{"org":"equipo","slug":"web","visibility":"private","role":"owner","description":"La web"}]}`))
		case "/api/v1/orgs/equipo/rules":
			_, _ = w.Write([]byte(`{"max_visibility":"internal","require_review":true,"max_token_days":30,"require_strong_auth":false}`))
		default:
			_, _ = w.Write([]byte(`{"data":[{"rule":"strong_auth","kind":"members","count":2,"blocked":true,"fix":"Activa una passkey."}]}`))
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		orden      []string
		pide, sale string
	}{
		{[]string{"organizaciones"}, "GET /api/v1/orgs", "equipo  owner [Dueño]  El equipo"},
		{[]string{"organizacion", "ver", "equipo"}, "GET /api/v1/orgs/equipo", "espacio en MB: 12  sin límite"},
		{[]string{"organizacion", "miembros", "equipo"}, "GET /api/v1/orgs/equipo/members", "@robot  agent  contributor"},
		{[]string{"organizacion", "externos", "equipo"}, "GET /api/v1/orgs/equipo/outside-collaborators", "web (reader [Lector])"},
		{[]string{"organizacion", "proyectos", "equipo"}, "GET /api/v1/orgs/equipo/projects", "equipo/web"},
		{[]string{"organizacion", "reglas", "equipo"}, "GET /api/v1/orgs/equipo/rules", "Vida máxima de un token: 30 días"},
		{[]string{"organizacion", "incumplimientos", "equipo"}, "GET /api/v1/orgs/equipo/rules/violations", "Activa una passkey."},
	} {
		code, out, errs := correr(dir, c.orden...)
		if code != salidaBien || vista != c.pide || !strings.Contains(out, c.sale) {
			t.Errorf("%v: %d %q %q %s", c.orden, code, vista, out, errs)
		}
	}
	vista = ""
	for _, orden := range [][]string{{"organizacion", "ver", ".."}, {"organizacion", "miembros", "a/b"}, {"organizacion", "ver"}} {
		if code, _, _ := correr(dir, orden...); code != salidaUso || vista != "" {
			t.Errorf("%v: %d %q", orden, code, vista)
		}
	}
}
