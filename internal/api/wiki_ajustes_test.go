package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["PUT /api/v1/projects/{org}/{project}/wiki/settings"] = struct{ api, web string }{"project.settings", "project.settings, como la portada de la wiki"}
}

// Quién edita la wiki lo ve y lo cambia quien mantiene; un agente la cierra pero no la abre.
func TestAPIAjustesDeWiki(t *testing.T) {
	f := withAccounts(t)
	f.withWiki()
	ctx := context.Background()
	for _, u := range []store.User{f.ana, f.bot} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/api/v1/projects/acme/abierto/wiki/settings"
	const on, off = `{"maintainers_only":true}`, `{"maintainers_only":false}`
	reader := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, _, _ := f.send("GET", path, reader, ""); code != 403 {
		t.Errorf("sin ajustes ve: %d", code)
	}
	if code, _, _ := f.send("PUT", path, reader, on); code != 403 {
		t.Errorf("sin ajustes cambia: %d", code)
	}
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, obj, _ := f.send("PUT", path, agent, on); code != 200 {
		t.Errorf("agente cierra: %d %v", code, obj)
	}
	if code, _, _ := f.send("PUT", path, agent, off); code != 403 {
		t.Errorf("agente abre: %d", code)
	}
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	if code, obj, _ := f.send("PUT", path, ana, off); code != 200 {
		t.Errorf("persona abre: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", path, ana, ""); code != 200 || obj["maintainers_only"] != false {
		t.Errorf("leer: %d %v", code, obj)
	}
}
