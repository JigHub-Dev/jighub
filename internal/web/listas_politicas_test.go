package web_test

// En las listas que abarcan varias organizaciones, cada una esconde lo suyo a quien deja fuera, y lo de la otra sigue.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"jighub/internal/config"
	"jighub/internal/jigd"
)

func TestLasListasDeVariasOrganizacionesRespetanCadaUna(t *testing.T) {
	t.Run("una empresa", func(t *testing.T) { listasPorOrganizacion(t, config.ModeSingle) })
	t.Run("nube", func(t *testing.T) { listasPorOrganizacion(t, config.ModeCloud) })
}

func listasPorOrganizacion(t *testing.T, modo config.Mode) {
	const vedado, libre = "marca-vedada", "marca-libre"
	e := newEnv(t, func(c *config.Config) { c.Mode = modo })
	e.login(t)
	ficha := tokenRe.FindString(expect(t, e.cpost(t, "/ajustes/tokens", url.Values{"nombre": {"CLI"}, "dias": {"30"},
		"permiso": {"project.read", "org.read"}, "alcance": {"todos"}}), 200, "Token «CLI»"))
	ana := mustUser(t, e, "ana")
	// El proyecto vedado es privado de «equipo», que es la que pone las reglas; el libre, privado de «otra», que no pone ninguna.
	e.sql(t, `INSERT INTO organizations (slug, name) VALUES ('otra', 'Otra')`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'owner' FROM organizations WHERE slug = 'otra'`, ana.ID)
	for org, proyecto := range map[string]string{"equipo": vedado, "otra": libre} {
		e.sql(t, `INSERT INTO projects (org_id, slug, name, jigd_project, visibility) SELECT id, $2::text, $2::text, $2::text, 'private' FROM organizations WHERE slug = $1`, org, proyecto)
	}
	// En la nube «exigir SSO» solo vale si la conexión la puso la administración (authz/sso.go). La pone otra cuenta.
	e.sql(t, `INSERT INTO users (handle, display_name, is_instance_admin) VALUES ('admin-sso', 'Admin', true)`)
	e.sql(t, `INSERT INTO sso_connections (org_id, issuer, client_id, client_secret_sealed, state, created_by)
		SELECT o.id, 'https://idp.example.com', 'c', '\x00', 'active', u.id FROM organizations o, users u WHERE o.slug = 'equipo' AND u.handle = 'admin-sso'`)
	// Un incidente abierto en cada uno, para que Inicio tenga algo que decir de los dos.
	lastJigd.mu.Lock()
	lastJigd.hook = func(op string, args map[string]any) (any, *jigd.Error, bool) {
		if p, _ := args["project"].(string); op == "verify_status" && (p == vedado || p == libre) {
			return map[string]any{"enabled": true, "tip": 3, "incident": map[string]any{"id": 1, "opened_ms": time.Now().Add(-time.Hour).UnixMilli(), "summary": "fallo en " + p}}, nil, true
		}
		return nil, nil, false
	}
	lastJigd.mu.Unlock()

	pide := func(ruta, ficha string) (int, string) {
		t.Helper()
		r := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "http://localhost:8080"+ruta, nil)
		if ficha == "" {
			r.AddCookie(e.cookie)
			r.Header.Set("Accept", "text/html")
		} else {
			r.Header.Set("Authorization", "Bearer "+ficha)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	// mira pide cada lista: lo de «otra» sale siempre, y lo de «equipo» solo si toca (en la web y, aparte, con la ficha).
	mira := func(estado string, web, api bool) {
		t.Helper()
		for _, ruta := range []string{"/", "/?trozo=arriba", "/buscar?q=marca", "/proyectos"} {
			code, got := pide(ruta, "")
			if code != http.StatusOK || !strings.Contains(got, libre) || strings.Contains(got, vedado) != web {
				t.Errorf("%s, %s: %d, sale lo libre = %v, sale lo vedado = %v y tocaba %v", estado, ruta, code,
					strings.Contains(got, libre), strings.Contains(got, vedado), web)
			}
		}
		code, got := pide("/api/v1/projects", ficha)
		if code != http.StatusOK || !strings.Contains(got, libre) || strings.Contains(got, vedado) != api {
			t.Errorf("%s, API de proyectos: %d, sale lo vedado = %v y tocaba %v: %.600s", estado, code, strings.Contains(got, vedado), api, got)
		}
		if code, got := pide("/api/v1/orgs/equipo/projects", ficha); strings.Contains(got, vedado) != api {
			t.Errorf("%s, API de la organización con reglas: %d, sale lo vedado = %v y tocaba %v", estado, code, !api, api)
		}
		if code, got := pide("/api/v1/orgs/otra/projects", ficha); code != http.StatusOK || !strings.Contains(got, libre) {
			t.Errorf("%s, API de la otra organización: %d sin lo suyo", estado, code)
		}
	}

	mira("sin reglas", true, true)
	for _, regla := range []struct {
		estado, pone, quita string
		api                 bool // con ficha se sigue viendo
	}{
		{"exige dos pasos", `UPDATE organizations SET require_strong_auth = true WHERE slug = 'equipo'`, `UPDATE organizations SET require_strong_auth = false`, false},
		{"exige SSO", `UPDATE organizations SET require_sso = true WHERE slug = 'equipo'`, `UPDATE organizations SET require_sso = false`, false},
		// La duración de la sesión no alcanza a las fichas, que no son una sesión y tienen su propio plazo (authz/duracion_sesion.go).
		{"sesión caducada", `UPDATE organizations SET session_max_hours = 2 WHERE slug = 'equipo'`, `UPDATE organizations SET session_max_hours = 0`, true},
		{"red no permitida", `INSERT INTO org_networks (org_id, cidrs) SELECT id, ARRAY['10.0.0.0/8'] FROM organizations WHERE slug = 'equipo'`, `DELETE FROM org_networks`, false},
	} {
		e.sql(t, `UPDATE sessions SET created_at = now() - interval '3 hours', confirmed_at = now() - interval '3 hours'`)
		e.sql(t, regla.pone)
		mira(regla.estado, false, regla.api)
		e.sql(t, regla.quita)
		mira("sin la regla «"+regla.estado+"»", true, true)
	}
}
