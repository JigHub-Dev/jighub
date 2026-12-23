package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// jhSession es quien entra por la sesión de `jh`.
func jhSession(u store.User, perms ...authz.Action) tokens.Principal {
	scope := authz.TokenScope{ID: uuid.New(), Permissions: map[authz.Action]bool{}}
	for _, p := range perms {
		scope.Permissions[p] = true
	}
	return tokens.Principal{Actor: authz.ActorOf(u).WithToken(scope), Token: store.ApiToken{ID: scope.ID, UserID: u.ID}, Audience: tokens.AudienceAPI}
}

// sendAs manda la petición como quien ya se autenticó.
func sendAs(h http.Handler, pr tokens.Principal, method, path, body string) (int, string) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req = req.WithContext(api.Internal(req.Context(), pr, "198.51.100.3"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestVisibilidadPorTokenPideElPermisoYQuePuedaHoy(t *testing.T) {
	m := withAccounts(t)
	const private, public = "/api/v1/projects/acme/cerrado/visibility", "/api/v1/projects/acme/abierto/visibility"
	perms := []authz.Action{authz.ProjectRead, authz.ProjectVisibility}
	ana := jhSession(m.ana, perms...)
	m.projectRole(t, m.priv, m.bot, "contributor")
	m.projectRole(t, m.pub, m.bot, "contributor")
	stays := func(slug, want, why string) {
		t.Helper()
		if got := m.project(t, slug).Visibility; got != want {
			t.Fatalf("%s: %s quedó %s", why, slug, got)
		}
	}
	no := func(pr tokens.Principal, path, why string) {
		t.Helper()
		if code, body := sendAs(m.h, pr, "PUT", path, `{"visibility":"public"}`); code != 403 {
			t.Fatalf("%s: %d %s", why, code, body)
		}
		stays("cerrado", "private", why)
	}

	no(ana, private, "quien solo mantiene")
	m.projectRole(t, m.priv, m.ana, "owner")
	no(jhSession(m.ana, authz.ProjectRead, authz.ProjectSettings), private, "dueña sin el permiso")
	// El agente sin el permiso marcado no lo consigue; con él y quien responde dueña, sí (proyectos_marcados_test.go).
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectLand)
	req := httptest.NewRequest("PUT", private, strings.NewReader(`{"visibility":"public"}`))
	req.Header.Set("Authorization", "Bearer "+bot)
	w := httptest.NewRecorder()
	m.h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("agente sin el permiso: %d %s", w.Code, w.Body)
	}
	if code, body := sendAs(m.h, ana, "PUT", public, `{"visibility":"private"}`); code != 403 {
		t.Fatalf("proyecto de otro dueño: %d %s", code, body)
	}
	stays("abierto", "public", "proyecto de otro dueño")

	if code, body := sendAs(m.h, ana, "PUT", private, `{"visibility":"public"}`); code != 200 || !strings.Contains(body, `"visibility":"public"`) {
		t.Fatalf("con permiso: %d %s", code, body)
	}
	stays("cerrado", "public", "con permiso")
	if !m.audited(t, "project.visibility", "cerrado") {
		t.Fatal("sin auditoría")
	}
}

// La organización es pública: que authz deje crear no basta para nacer público.
func TestCrearPublicoConTokenPidePermisoDeVisibilidad(t *testing.T) {
	e := setupEmpty(t)
	e.role(t, e.ana, "maintainer")
	const body = `{"slug":"nuevo","visibility":"public"}`
	if code, got := sendAs(e.h, jhSession(e.ana, authz.ProjectCreate, authz.ProjectRead, authz.OrgRead), "POST", emptyURL, body); code != 403 {
		t.Fatalf("publicar sin project.visibility: %d %s", code, got)
	}
	if n := e.count(t, "SELECT count(*) FROM projects WHERE slug = 'nuevo'"); n != 0 {
		t.Fatalf("quedó %d proyecto", n)
	}
	con := jhSession(e.ana, authz.ProjectCreate, authz.ProjectVisibility, authz.ProjectRead, authz.OrgRead)
	if code, got := sendAs(e.h, con, "POST", emptyURL, body); code != 201 || !strings.Contains(got, `"visibility":"public"`) {
		t.Fatalf("con permiso: %d %s", code, got)
	}

	// El agente de una persona: sin el permiso marcado no; con él, sí, y el proyecto queda público.
	const otro = `{"slug":"del-bot","visibility":"public"}`
	post := func(token string) (int, string) {
		req := httptest.NewRequest("POST", emptyURL, strings.NewReader(otro))
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, got := post(e.token(t, e.bot, e.ana, authz.ProjectCreate, authz.ProjectRead, authz.OrgRead)); code != 403 {
		t.Fatalf("agente sin el permiso: %d %s", code, got)
	}
	if code, got := post(e.token(t, e.bot, e.ana, authz.ProjectCreate, authz.ProjectVisibility, authz.ProjectRead, authz.OrgRead)); code != 201 ||
		!strings.Contains(got, `"visibility":"public"`) {
		t.Fatalf("agente con el permiso: %d %s", code, got)
	}
}
