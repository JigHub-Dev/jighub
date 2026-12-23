package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestBuscarMiembrosNoAbreOtraOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	ana := f.token(t, f.ana, f.ana, authz.OrgRead)
	if code, o, arr, _ := f.get("/api/v1/orgs/acme/members?q=bet&role=contributor&kind=person", ana); code != 200 || len(arr) != 1 || slugs(arr, "handle")[0] != "beto" {
		t.Fatalf("buscar: %d %v", code, o)
	}
	if code, o, arr, _ := f.get("/api/v1/orgs/acme/members?q=carla", ana); code != 200 || len(arr) != 0 {
		t.Fatalf("alguien de otra organización: %d %v", code, o)
	}
	if code, o, _, _ := f.get("/api/v1/orgs/otra/members?q=carla", ana); code != 404 {
		t.Fatalf("la ajena: %d %v", code, o)
	}
	if code, o, _, _ := f.get("/api/v1/orgs/acme/members?role=jefe", ana); code != 400 {
		t.Fatalf("un rol que no existe: %d %v", code, o)
	}
}
