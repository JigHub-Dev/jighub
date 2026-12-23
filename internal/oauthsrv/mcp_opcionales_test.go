package oauthsrv_test

import (
	"net/url"
	"slices"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
	"jighub/internal/store"
)

func TestClienteMCPSoloRecibeLoQueSeMarca(t *testing.T) {
	e := newEnv(t)
	app, err := e.q.CreateOAuthApp(e.ctx, store.CreateOAuthAppParams{ClientID: "jhc_mcp", Name: "Cliente MCP", Dynamic: true, RegisteredIp: "198.51.100.3",
		RedirectUris: []string{redirect}, Scopes: []string{"project.read"}})
	if err != nil {
		t.Fatal(err)
	}
	request := func(resource string) oauthsrv.Authorization {
		t.Helper()
		az, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read", State: "s",
			CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256", Resources: []string{resource}})
		if f != nil {
			t.Fatal(f)
		}
		return *az
	}
	pair := func(user store.User, extra ...string) (string, string) {
		t.Helper()
		to, err := e.svc.Approve(e.ctx, e.caller(user), request(e.svc.MCPResource()), oauthsrv.Selection{All: true, Extra: extra})
		if err != nil {
			t.Fatal(err)
		}
		u, err := url.Parse(to)
		if err != nil {
			t.Fatal(err)
		}
		status, body := e.exchange(app, u.Query().Get("code"))
		if status != 200 {
			t.Fatalf("canje: %d %v", status, body)
		}
		access, _ := body["access_token"].(string)
		refresh, _ := body["refresh_token"].(string)
		return access, refresh
	}
	can := func(access string, act authz.Action) bool {
		t.Helper()
		pr, err := e.tok.AuthenticateMCP(e.ctx, access, "203.0.113.7")
		if err != nil {
			t.Fatal(err)
		}
		return e.az.Can(e.ctx, pr.Actor, act, authz.ProjectRes(e.proj))
	}

	plain, _ := pair(e.ana)
	if can(plain, authz.ProjectChecks) || can(plain, authz.ProjectVisibility) {
		t.Fatal("sin marcar nada no gana permisos")
	}
	access, refresh := pair(e.ana, "project.checks", "project.visibility")
	if !can(access, authz.ProjectChecks) || !can(access, authz.ProjectVisibility) || can(access, authz.ProjectDeploy) {
		t.Fatal("lleva justo lo marcado")
	}
	if status, body := e.refresh(app, refresh); status != 200 {
		t.Fatalf("refresco: %d %v", status, body)
	} else if again, _ := body["access_token"].(string); !can(again, authz.ProjectChecks) {
		t.Fatal("al refrescar conserva lo marcado")
	}
	if can(plain, authz.ProjectChecks) {
		t.Fatal("lo ya conectado no gana nada")
	}
	// Otra cuenta: marcar no da más de lo que ella puede.
	other, _ := pair(e.cora, "project.land", "project.visibility")
	if can(other, authz.ProjectLand) || can(other, authz.ProjectVisibility) {
		t.Fatal("quien solo lee no publica ni une")
	}
	// Fuera de MCP no hay casillas.
	if x := e.svc.Extras(request(e.svc.APIResource())); len(x) != 0 {
		t.Fatalf("casillas en la API: %v", x)
	}
	if _, err := e.svc.Approve(e.ctx, e.caller(e.ana), request(e.svc.APIResource()), oauthsrv.Selection{All: true, Extra: []string{"project.land"}}); err == nil {
		t.Fatal("la API aceptó un permiso no pedido")
	}
	if x := e.svc.Extras(request(e.svc.MCPResource())); !slices.ContainsFunc(x, func(i oauthsrv.ScopeInfo) bool { return i.Scope == "project.deploy" }) {
		t.Fatalf("falta la casilla de despliegues: %v", x)
	}
}
