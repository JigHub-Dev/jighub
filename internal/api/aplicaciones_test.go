package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

func TestAplicacionesPorLaAPI(t *testing.T) {
	ctx := context.Background()
	f := setup(t)
	az := authz.New(f.q)
	f.h = api.New(api.Deps{Q: f.q, Authz: az, Tokens: f.tok, BaseURL: "https://hub.example.com", Apps: oauthsrv.New(f.pool, az, "https://hub.example.com")})

	app, err := f.q.CreateOAuthApp(ctx, store.CreateOAuthAppParams{ClientID: "jhc_panel", Name: "Panel de revisión", HomepageUrl: "https://panel.example.com",
		OwnerUserID: &f.beto.ID, RedirectUris: []string{"https://panel.example.com/cb"}, Scopes: []string{"project.read"}})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, list, _ := f.get("/api/v1/apps", ""); code != http.StatusOK || len(list) != 0 {
		t.Fatalf("directorio vacío: %d %v", code, list)
	}
	if code, _, _, _ := f.get("/api/v1/apps/jhc_panel", ""); code != http.StatusNotFound {
		t.Errorf("sin publicar: %d", code)
	}
	if _, err := f.pool.Exec(ctx, `INSERT INTO app_listings (app_id, summary, category, reasons, status) VALUES ($1, 'Ordena las propuestas.', 'revision', '{"project.read":"Para listar."}', 'aprobada')`, app.ID); err != nil {
		t.Fatal(err)
	}
	code, _, list, _ := f.get("/api/v1/apps?category=revision&q=panel", "")
	if code != http.StatusOK || len(list) != 1 {
		t.Fatalf("directorio: %d %v", code, list)
	}
	code, card, _, _ := f.get("/api/v1/apps/jhc_panel", "")
	scopes, _ := card["scopes"].([]any)
	if code != http.StatusOK || len(scopes) != 1 || scopes[0].(map[string]any)["reason"] != "Para listar." {
		t.Errorf("ficha: %d %v", code, card)
	}

	if _, err := f.pool.Exec(ctx, `INSERT INTO app_installations (app_id, org_id, scopes, installed_by) VALUES ($1, $2, '{project.read}', $3)`, app.ID, f.org.ID, f.ana.ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _, _ := f.get("/api/v1/user/apps", ""); code != http.StatusUnauthorized {
		t.Errorf("sin token: %d", code)
	}
	orgTok := f.token(t, f.ana, f.ana, authz.OrgRead, authz.UserRead)
	if code, _, _, _ := f.get("/api/v1/orgs/acme/apps", orgTok); code != http.StatusForbidden {
		t.Errorf("quien no es dueña: %d", code)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	code, _, list, _ = f.get("/api/v1/orgs/acme/apps", orgTok)
	if code != http.StatusOK || len(list) != 1 || list[0].(map[string]any)["installed"] != true {
		t.Fatalf("la lista de la organización: %d %v", code, list)
	}
	limited, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "uno", Permissions: []authz.Action{authz.OrgRead}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _, _ := f.get("/api/v1/orgs/acme/apps", limited); code == http.StatusOK {
		t.Error("un token limitado a proyectos no lee lo de la organización entera")
	}
	if code, _, list, _ := f.get("/api/v1/user/apps", orgTok); code != http.StatusOK || len(list) != 0 {
		t.Errorf("las de la cuenta: %d %v", code, list)
	}
}
