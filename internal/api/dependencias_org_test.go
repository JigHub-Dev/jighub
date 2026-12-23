package api_test

import (
	"context"
	"fmt"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// Los avisos de la organización juntan solo los proyectos en los que quien llama puede entrar cambios: del privado que no lee
// no sale nada, y sin poder en ninguno se dice.
func TestAvisosDeDependenciasDeLaOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.a.SetTools(api.Tools{Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	for _, x := range []struct {
		p        store.Project
		severity string
	}{{f.pub, "low"}, {f.priv, "critical"}} {
		if _, err := f.pool.Exec(ctx, `INSERT INTO deps_alert (project_id, ecosystem, name, version, vuln_id, severity, first_tx)
			VALUES ($1, 'Go', 'example.com/x', '1.0.0', 'GO-2026-0001', $2, 1)`, x.p.ID, x.severity); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/orgs/acme/dependency-alerts"
	projects := func(token, query string) (int, string) {
		code, _, arr := f.send("GET", path+query, token, "")
		return code, fmt.Sprint(slugs(arr, "project"))
	}

	if code, _ := projects("", ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	lander := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	if code, got := projects(lander, ""); code != 200 || got != "[acme/cerrado acme/abierto]" {
		t.Fatalf("lo más grave primero: %d %s", code, got)
	}
	if code, got := projects(lander, "?severity=low"); code != 200 || got != "[acme/abierto]" {
		t.Fatalf("filtro: %d %s", code, got)
	}
	if code, _ := projects(lander, "?severity=otra"); code != 400 {
		t.Fatalf("gravedad inventada: %d", code)
	}
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)
	if code, got := projects(beto, ""); code == 200 && got != "[acme/abierto]" {
		t.Fatalf("sin acceso al privado: %d %s", code, got)
	}
	if code, obj, _ := f.send("GET", path, f.token(t, f.ana, f.ana, authz.ProjectRead), ""); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("sin poder entrar cambios: %d %v", code, obj)
	}
}
