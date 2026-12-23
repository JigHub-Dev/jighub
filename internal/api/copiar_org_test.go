package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestCompararLaConfiguracionPorLaAPI(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	f.withToolsJig(t, jigHandler)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}))
	mine, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "filial", Name: "Filial", Private: true})
	must(err)
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	must(err)
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	must(err)
	must(f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: mine.ID, UserID: f.ana.ID, Role: "owner"}))
	must(f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: carla.ID, Role: "owner"}))
	must(f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: mine.ID, UserID: carla.ID, Role: "maintainer"}))
	_, err = f.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: f.org.ID, Slug: "nucleo", Name: "Núcleo"})
	must(err)

	const path = "/api/v1/orgs/filial/config-compare?from=acme"
	marked := f.token(t, f.ana, f.ana, authz.OrgRead, authz.OrgSecurityRead)
	code, body, _, _ := f.get(path, marked)
	if code != 200 {
		t.Fatalf("dueña de las dos: %d %v", code, body)
	}
	if got := slugs(body["changes"].([]any), "setting"); strings.Join(got, ",") != "team:nucleo" {
		t.Errorf("cambios: %v", got)
	}

	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.OrgRead)); code != 403 {
		t.Errorf("sin marcar el permiso: %d", code)
	}
	// Ni el origen ajeno, ni el destino ajeno, ni ser dueña de una sola.
	for _, x := range []struct {
		why, path, token string
	}{
		{"origen ajeno", "/api/v1/orgs/filial/config-compare?from=otra", marked},
		{"destino ajeno", "/api/v1/orgs/otra/config-compare?from=acme", marked},
		{"mantenedora del destino y sin el origen", path, f.token(t, carla, carla, authz.OrgRead, authz.OrgSecurityRead)},
		{"dueña solo del origen", "/api/v1/orgs/filial/config-compare?from=otra", f.token(t, carla, carla, authz.OrgRead, authz.OrgSecurityRead)},
	} {
		code, body, _, _ := f.get(x.path, x.token)
		if code != 403 && code != 404 {
			t.Errorf("%s: %d %v", x.why, code, body)
		}
		if body["changes"] != nil {
			t.Errorf("%s ve la comparación: %v", x.why, body)
		}
	}
}
