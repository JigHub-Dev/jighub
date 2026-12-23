package api_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestDescargarMiembrosNoAbreOtraOrganizacion(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.h = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com"})
	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra", Private: true})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "=Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: carla.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	team, err := f.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: f.org.ID, Slug: "revisores", Name: "Revisores"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: team.ID, OrgID: f.org.ID, UserID: f.beto.ID}); err != nil {
		t.Fatal(err)
	}
	csvOf := func(path, token string) (int, string) {
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "198.51.100.3:5555"
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	ana := f.token(t, f.ana, f.ana, authz.OrgRead)
	code, body := csvOf("/api/v1/orgs/acme/members-export", ana)
	if code != 200 || !strings.Contains(body, "beto,BETO,person,contributor,") || !strings.Contains(body, "revisores") || strings.Contains(body, "carla") {
		t.Fatalf("la lista de acme: %d %s", code, body)
	}
	if code, body := csvOf("/api/v1/orgs/acme/members-export?q=bet", ana); code != 200 || strings.Contains(body, "\nana,") {
		t.Fatalf("con filtro: %d %s", code, body)
	}
	if code, body := csvOf("/api/v1/orgs/otra/members-export", ana); code != 404 || strings.Contains(body, "carla") {
		t.Fatalf("la ajena: %d %s", code, body)
	}
	theirs := f.token(t, carla, carla, authz.OrgRead)
	if code, body := csvOf("/api/v1/orgs/acme/members-export", theirs); code != 404 || strings.Contains(body, "beto") {
		t.Fatalf("desde otra organización: %d %s", code, body)
	}
	// Un nombre que empieza como una fórmula sale como texto.
	if code, body := csvOf("/api/v1/orgs/otra/members-export", theirs); code != 200 || !strings.Contains(body, "'=Carla") {
		t.Fatalf("la suya: %d %s", code, body)
	}
}
