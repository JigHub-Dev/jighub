package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Crear pide la marca, no lo hace un agente, y la organización es solo de quien la creó: otra cuenta no la ve.
func TestAPICrearOrganizacion(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	ctx := context.Background()
	const path, body = "/api/v1/orgs", `{"slug":"taller","name":"Taller"}`
	beto := f.token(t, f.beto, f.beto, authz.OrgCreate, authz.OrgRead)
	if code, _, _ := f.send("POST", path, f.token(t, f.beto, f.beto, authz.OrgRead), body); code != 403 {
		t.Errorf("sin la marca: %d", code)
	}
	if code, _, _ := f.send("POST", path, f.token(t, f.bot, f.ana, authz.OrgCreate), body); code != 403 {
		t.Errorf("un agente: %d", code)
	}
	// La instalación de la prueba no deja crear a cualquiera: ni con la marca.
	if code, _, _ := f.send("POST", path, beto, body); code != 403 {
		t.Errorf("instalación cerrada: %d", code)
	}
	if _, err := f.q.GetOrgBySlug(ctx, "taller"); err == nil {
		t.Fatal("se creó sin permiso")
	}
	f.acc.OpenOrgCreation = true
	code, obj, _ := f.send("POST", path, beto, body)
	if code != 201 || obj["slug"] != "taller" || obj["role"] != "owner" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	org, err := f.q.GetOrgBySlug(ctx, "taller")
	if err != nil || !org.Private {
		t.Fatalf("no nació privada: %+v %v", org, err)
	}
	if _, err := f.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: f.ana.ID}); err == nil {
		t.Error("otra cuenta quedó dentro")
	}
	if code, _, _, _ := f.get("/api/v1/orgs/taller", f.token(t, f.ana, f.ana, authz.OrgRead)); code != 404 {
		t.Errorf("otra cuenta la ve: %d", code)
	}
}
