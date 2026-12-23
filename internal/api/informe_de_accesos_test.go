package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestElInformeDeAccesosPorLaAPI(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	const org, proj = "/api/v1/orgs/acme/access-report", "/api/v1/projects/acme/cerrado/access-report"

	marcado := f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead, authz.OrgAccessReport, authz.ProjectAccessReport)
	for _, path := range []string{org, org + "?project=cerrado", org + "?account=beto", proj, "/api/v1/user/access-report"} {
		token := marcado
		if path == "/api/v1/user/access-report" {
			token = f.token(t, f.ana, f.ana, authz.UserRead)
		}
		if code, body, _, _ := f.get(path, token); code != 200 {
			t.Errorf("%s: %d %v", path, code, body)
		}
	}
	// Sin marcar el permiso no basta con ser dueña.
	sinMarca := f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead)
	for _, path := range []string{org, proj} {
		if code, _, _, _ := f.get(path, sinMarca); code != 403 {
			t.Errorf("%s sin el permiso: %d", path, code)
		}
	}
	// Otra cuenta de la organización, que no administra, no lo ve aunque marque el permiso.
	beto := f.token(t, f.beto, f.beto, authz.OrgRead, authz.ProjectRead, authz.OrgAccessReport, authz.ProjectAccessReport)
	if code, _, _, _ := f.get(org, beto); code != 403 {
		t.Errorf("un miembro ve el informe de la organización: %d", code)
	}
	if code, _, _, _ := f.get(proj, beto); code != 404 {
		t.Errorf("quien no lee el proyecto privado: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/user/access-report?agent="+f.bot.Handle, f.token(t, f.beto, f.beto, authz.UserRead)); code != 404 {
		t.Errorf("el agente de otra persona: %d", code)
	}
	if code, _, _, h := f.get(org+"?format=csv", marcado); code != 200 || h.Get("Content-Type") != "text/csv; charset=utf-8" {
		t.Errorf("csv: %d %v", code, h)
	}
}
