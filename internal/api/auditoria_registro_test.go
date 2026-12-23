package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// El registro se lee con el permiso marcado y siendo dueño; otra organización no ve nada.
func TestLaAuditoriaPorLaAPI(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withToolsJig(t, jigHandler)
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	// Beto es dueño de otra organización y solo colabora en esta.
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: f.beto.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.acc.CreateTeam(ctx, f.caller(f.ana), f.org, "solo-acme", "Solo acme", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.acc.CreateTeam(ctx, f.caller(f.beto), other, "solo-otra", "Solo otra", ""); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/audit-log"
	marcado := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgAudit)
	code, _, arr, _ := f.get(path, marcado)
	if code != 200 || len(arr) == 0 {
		t.Fatalf("dueña con el permiso: %d %v", code, arr)
	}
	for _, v := range arr {
		if org := v.(map[string]any)["org"]; org != "acme" {
			t.Errorf("sale un hecho de %v", org)
		}
	}
	if code, body, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.OrgRead)); code != 403 {
		t.Errorf("sin marcar el permiso: %d %v", code, body)
	}
	beto := f.token(t, f.beto, f.beto, authz.OrgRead, authz.OrgAudit)
	for _, p := range []string{path, path + "/export", "/api/v1/orgs/acme/audit-streams"} {
		if code, _, _, _ := f.get(p, beto); code != 403 && code != 404 {
			t.Errorf("%s: quien no es dueño: %d", p, code)
		}
	}
	code, _, arr, _ = f.get("/api/v1/orgs/otra/audit-log", beto)
	if code != 200 {
		t.Fatalf("la suya: %d", code)
	}
	for _, v := range arr {
		if org := v.(map[string]any)["org"]; org != "otra" {
			t.Errorf("la otra organización ve un hecho de %v", org)
		}
	}
	// El agente de la dueña, con el permiso marcado.
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if code, body, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.OrgRead, authz.OrgAudit)); code != 200 {
		t.Errorf("el agente de la dueña: %d %v", code, body)
	}
	req := httptest.NewRequest(http.MethodGet, path+"/export?format=csv", nil)
	req.Header.Set("Authorization", "Bearer "+marcado)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "fecha_utc") {
		t.Fatalf("exportar: %d %s", w.Code, w.Body.String())
	}
	if code, _, arr, _ := f.get(path+"?action=audit.exported", marcado); code != 200 || len(arr) != 1 {
		t.Errorf("la exportación queda anotada: %d %v", code, arr)
	}
}
