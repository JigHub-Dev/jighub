package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func TestLasAltasSoloLasVeQuienAdministraPorLaAPI(t *testing.T) {
	f := setup(t)
	const path = "/api/v1/instance/registration"
	f.a.SetRegistrationStatus(func(context.Context) (api.RegistrationStatus, error) {
		return api.RegistrationStatus{Effective: "closed", Configured: "open"}, nil
	})
	if code, _, _, _ := f.get(path, ""); code != http.StatusUnauthorized {
		t.Fatalf("sin token: %d", code)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("sin administrar: %d", code)
	}
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	code, obj, _, _ := f.get(path, f.token(t, f.ana, f.ana, authz.UserRead, authz.InstanceManage))
	if code != http.StatusOK || obj["effective"] != "closed" || obj["configured"] != "open" {
		t.Fatalf("la administradora: %d %v", code, obj)
	}
	if code, _, _, _ := f.get(path, f.token(t, f.bot, f.ana, authz.UserRead, authz.InstanceManage)); code != http.StatusForbidden {
		t.Fatalf("agente: %d", code)
	}
}

func TestLasAltasSeCierranPorLaAPI(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a
	const path = "/api/v1/instance/registration"
	f.a.SetRegistrationStatus(func(ctx context.Context) (api.RegistrationStatus, error) {
		rules, err := accounts.ReadSignupRules(ctx, f.q)
		return api.RegistrationStatus{Effective: accounts.StricterPolicy("open", rules.Policy), Configured: "open", ClosedByAdmin: rules.Policy,
			AdminDomains: rules.Domains, AdminBlocked: rules.Blocked}, err
	})
	if err := f.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: f.ana.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	f.ana.IsInstanceAdmin = true
	if code, _, _ := f.send("PUT", path, f.token(t, f.ana, f.ana, authz.UserRead), `{"closed_by_admin":"closed"}`); code != http.StatusForbidden {
		t.Fatalf("sin user.notifications: %d", code)
	}
	token := f.token(t, f.ana, f.ana, authz.UserRead, authz.UserNotifications, authz.InstanceManage)
	code, obj, _ := f.send("PUT", path, token, `{"admin_domains":["Empresa.example"]}`)
	if code != http.StatusOK || obj["effective"] != "open" {
		t.Fatalf("dominios: %d %v", code, obj)
	}
	if code, obj, _ = f.send("PUT", path, token, `{"closed_by_admin":"invite"}`); code != http.StatusOK || obj["effective"] != "invite" {
		t.Fatalf("invitación: %d %v", code, obj)
	}
	rules, err := accounts.ReadSignupRules(context.Background(), f.q)
	if err != nil || len(rules.Domains) != 1 || rules.Domains[0] != "empresa.example" || rules.Policy != "invite" {
		t.Fatalf("lo que no se nombra se queda: %v %+v", err, rules)
	}
	if code, _, _ = f.send("PUT", path, token, `{}`); code != http.StatusUnprocessableEntity {
		t.Fatalf("sin nada que cerrar: %d", code)
	}
}
