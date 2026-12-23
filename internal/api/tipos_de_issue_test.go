package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	for _, route := range []string{"POST /api/v1/orgs/{org}/issue-types", "PATCH /api/v1/orgs/{org}/issue-types/{type}", "DELETE /api/v1/orgs/{org}/issue-types/{type}"} {
		escrituras[route] = struct{ api, web string }{"org.issue_types", "org.settings, como la página de tipos de issue"}
	}
}

// Los tipos de issue piden la marca y ser dueña; la dueña de otra organización no ve ni toca los de esta.
func TestAPITiposDeIssue(t *testing.T) {
	f := withAccounts(t)
	f.withIssues()
	ctx := context.Background()
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: f.beto.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/issue-types"
	olga := f.token(t, f.olga, f.olga, authz.OrgRead, authz.OrgIssueTypes)
	for name, token := range map[string]string{
		"sin la marca": f.token(t, f.olga, f.olga, authz.OrgRead),
		"no es dueña":  f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgIssueTypes),
		"otra dueña":   f.token(t, f.beto, f.beto, authz.OrgRead, authz.OrgIssueTypes),
	} {
		if code, _, _ := f.send("GET", path, token, ""); code != 403 && code != 404 {
			t.Errorf("%s ve: %d", name, code)
		}
		if code, _, _ := f.send("POST", path, token, `{"name":"Deuda","color":"888888"}`); code != 403 && code != 404 {
			t.Errorf("%s crea: %d", name, code)
		}
	}
	code, obj, _ := f.send("POST", path, olga, `{"name":"Deuda","color":"888888"}`)
	if code != 201 || obj["name"] != "Deuda" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	id, _ := obj["id"].(string)
	if code, _, _ := f.send("POST", path, olga, `{"name":"deuda","color":"888888"}`); code != 409 {
		t.Errorf("repetido: %d", code)
	}
	if code, obj, _ := f.send("PATCH", path+"/Deuda", olga, `{"color":"112233"}`); code != 200 || obj["color"] != "112233" || obj["name"] != "Deuda" {
		t.Errorf("cambiar: %d %v", code, obj)
	}
	// El identificador de un tipo de esta organización no sirve desde otra.
	beto := f.token(t, f.beto, f.beto, authz.OrgRead, authz.OrgIssueTypes)
	if code, _, _ := f.send("DELETE", "/api/v1/orgs/otra/issue-types/"+id+"?confirm=true", beto, ""); code != 404 {
		t.Errorf("borrar el ajeno: %d", code)
	}
	if code, obj, _ := f.send("DELETE", path+"/"+id, olga, ""); code != 200 || obj["removed"] != false {
		t.Errorf("sin confirm: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", path+"/"+id+"?confirm=true", olga, ""); code != 200 || obj["removed"] != true {
		t.Errorf("borrar: %d %v", code, obj)
	}
}
