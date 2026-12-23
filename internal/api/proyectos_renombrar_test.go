package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestRenombrarPorTokenPideElPermisoYQuePuedaHoy(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	const path, body = "/api/v1/projects/acme/cerrado/slug", `{"slug":"nuevo-nombre"}`
	perms := []authz.Action{authz.ProjectRead, authz.ProjectRename}
	olga := jhSession(m.olga, perms...)
	m.projectRole(t, m.priv, m.ana, "owner")
	m.projectRole(t, m.priv, m.bot, "contributor")

	// Ser dueña del proyecto no basta: lo decide un dueño de la organización.
	if code, got := sendAs(m.h, jhSession(m.ana, perms...), "PUT", path, body); code != 403 {
		t.Fatalf("sin ser dueña de la organización: %d %s", code, got)
	}
	if code, got := sendAs(m.h, jhSession(m.olga, authz.ProjectRead, authz.ProjectSettings), "PUT", path, body); code != 403 {
		t.Fatalf("sin el permiso: %d %s", code, got)
	}
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.ProjectSettings)
	req := httptest.NewRequest("PUT", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+bot)
	w := httptest.NewRecorder()
	m.h.ServeHTTP(w, req)
	if w.Code != 403 {
		t.Fatalf("agente sin el permiso: %d %s", w.Code, w.Body)
	}
	other, err := m.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "ajeno", Name: "Ajeno", JigdProject: "otra.ajeno", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if code, got := sendAs(m.h, olga, "PUT", "/api/v1/projects/otra/ajeno/slug", body); code != 403 {
		t.Fatalf("proyecto de otro dueño: %d %s", code, got)
	}
	m.project(t, "cerrado") // nada cambió

	if code, got := sendAs(m.h, olga, "PUT", path, body); code != 200 || !strings.Contains(got, `"slug":"nuevo-nombre"`) {
		t.Fatalf("con permiso: %d %s", code, got)
	}
	m.project(t, "nuevo-nombre")
	var n int
	if err := m.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE resource_id = 'nuevo-nombre' AND actor_id = $1", m.olga.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría: %d %v", n, err)
	}

	// El agente con el permiso marcado: no mientras quien responde no sea dueña de la organización; después, sí.
	con := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.ProjectRename)
	send := func() (int, string) {
		req := httptest.NewRequest("PUT", "/api/v1/projects/acme/nuevo-nombre/slug", strings.NewReader(`{"slug":"otro-nombre"}`))
		req.Header.Set("Authorization", "Bearer "+con)
		w := httptest.NewRecorder()
		m.h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	if code, got := send(); code != 403 {
		t.Fatalf("quien responde no puede: %d %s", code, got)
	}
	if err := m.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: m.org.ID, UserID: m.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if code, got := send(); code != 200 || !strings.Contains(got, `"slug":"otro-nombre"`) {
		t.Fatalf("agente con permiso: %d %s", code, got)
	}
	if err := m.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE resource_id = 'otro-nombre' AND actor_id = $1 AND on_behalf_of = $2",
		m.bot.ID, m.ana.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría del agente: %d %v", n, err)
	}
}
