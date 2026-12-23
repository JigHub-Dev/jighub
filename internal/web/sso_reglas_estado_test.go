package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// El estado de identidad dice las reglas de grupos a una dueña, y a nadie de fuera.
func TestElEstadoDeIdentidadDiceLasReglasDeGrupos(t *testing.T) {
	e := newSSOEnv(t)
	e.arm(t)
	e.do(t, http.MethodPost, "/orgs/equipo/seguridad/sso/grupos", url.Values{"grupo": {"dev"}, "rol_grupo": {"maintainer"}}, e.cookie)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	as := func(handle string) (accounts.IdentityStatus, error) {
		u := mustUser(t, e.env, handle)
		return e.srv.Accounts().OrgIdentity(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"}, org)
	}
	got, err := as("ana")
	if err != nil || got.SSO == nil || got.SSO.GroupRules != 1 || len(got.SSO.Rules) != 1 || got.SSO.Rules[0].Group != "dev" || got.SSO.Rules[0].Role != "maintainer" {
		t.Fatalf("la dueña: %v %+v", err, got.SSO)
	}
	if _, err := e.pl.Exec(ctx, `INSERT INTO users (handle, display_name) VALUES ('ajena', 'Ajena')`); err != nil {
		t.Fatal(err)
	}
	if got, err := as("ajena"); err == nil || got.SSO != nil {
		t.Fatalf("de fuera: %v %+v", err, got.SSO)
	}
}
