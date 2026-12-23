package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["DELETE /api/v1/orgs/{org}/outside-collaborators/{account}"] = struct{ api, web string }{"org.outside.remove", "org.members.manage, como la página de externos"}
}

// Quitar externos pide la marca y ser dueña; la dueña de otra organización no toca ni ve lo de esta, y sin confirm no se quita
// nada.
func TestAPIQuitarColaboradorExterno(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	priv := m.project(t, "cerrado")
	if err := m.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: m.org.ID, ProjectID: priv.ID, UserID: &m.out.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	other, err := m.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: m.beto.ID, Role: string(authz.RoleOwner)}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/orgs/acme/outside-collaborators/fuera"
	olga := m.token(t, m.olga, m.olga, authz.OrgRead, authz.OrgOutsideRemove)
	roles := func() int32 {
		n, err := m.q.CountDirectRolesInOrg(ctx, store.CountDirectRolesInOrgParams{OrgID: m.org.ID, UserID: m.out.ID})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	for name, token := range map[string]string{
		"sin la marca":     m.token(t, m.olga, m.olga, authz.OrgRead),
		"una mantenedora":  m.token(t, m.mara, m.mara, authz.OrgRead, authz.OrgOutsideRemove),
		"otra dueña":       m.token(t, m.beto, m.beto, authz.OrgRead, authz.OrgOutsideRemove),
		"la propia cuenta": m.token(t, m.out, m.out, authz.OrgRead, authz.OrgOutsideRemove),
	} {
		if code, _, _ := m.send("DELETE", path+"?confirm=true", token, ""); code != 403 && code != 404 {
			t.Errorf("%s: %d", name, code)
		}
	}
	if code, _, _ := m.send("DELETE", "/api/v1/orgs/otra/outside-collaborators/fuera?confirm=true", m.token(t, m.beto, m.beto, authz.OrgRead, authz.OrgOutsideRemove), ""); code != 404 {
		t.Errorf("en su organización no es externa: %d", code)
	}
	for _, who := range []string{"nadie", "ana"} {
		if code, _, _ := m.send("DELETE", "/api/v1/orgs/acme/outside-collaborators/"+who+"?confirm=true", olga, ""); code != 404 && code != 409 {
			t.Errorf("@%s: %d", who, code)
		}
	}
	code, obj, _ := m.send("DELETE", path, olga, "")
	if code != 200 || obj["removed"] != false || roles() != 1 {
		t.Fatalf("sin confirm: %d %v", code, obj)
	}
	if code, _, _ := m.send("DELETE", path+"?project=abierto&confirm=true", olga, ""); code != 404 || roles() != 1 {
		t.Errorf("un acceso que no tiene: %d", code)
	}
	if code, obj, _ := m.send("DELETE", path+"?project=cerrado&confirm=true", olga, ""); code != 200 || obj["removed"] != true {
		t.Fatalf("quitar: %d %v", code, obj)
	}
	if roles() != 0 {
		t.Error("sigue con el acceso")
	}
}
