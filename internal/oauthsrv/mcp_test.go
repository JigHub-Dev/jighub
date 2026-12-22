package oauthsrv_test

import (
	"net/url"
	"testing"

	"jighub/internal/oauthsrv"
)

// Un token pedido para /mcp no vale en la API ni hacia jigd, y uno de la API no vale en /mcp.
func TestUnTokenEsDeUnSoloRecurso(t *testing.T) {
	e := newEnv(t)
	app, _ := e.newApp(e.ana, false, "project.read")
	issue := func(resource string) string {
		t.Helper()
		az, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read",
			State: "estado-1", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256", Resources: []string{resource}})
		if f != nil {
			t.Fatalf("ParseAuthRequest %s: %v", resource, f)
		}
		to, err := e.svc.Approve(e.ctx, e.caller(e.ana), *az, oauthsrv.Selection{All: true})
		if err != nil {
			t.Fatal(err)
		}
		u, _ := url.Parse(to)
		status, out := e.post(e.token, url.Values{"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")}, "client_id": {app.ClientID},
			"redirect_uri": {redirect}, "code_verifier": {verifier}, "resource": {resource}})
		if status != 200 {
			t.Fatalf("canje para %s: %d %v", resource, status, out)
		}
		return out["access_token"].(string)
	}
	mcpTok, apiTok := issue("https://hub.example.com/mcp"), issue("https://hub.example.com/api/v1")
	if _, err := e.tok.AuthenticateMCP(e.ctx, mcpTok, "203.0.113.7"); err != nil {
		t.Fatalf("el token de /mcp vale en /mcp: %v", err)
	}
	if _, err := e.tok.Authenticate(e.ctx, mcpTok, "203.0.113.7"); err == nil {
		t.Fatal("el token de /mcp no puede valer en la API")
	}
	if _, err := e.tok.AuthenticateMCP(e.ctx, apiTok, "203.0.113.7"); err == nil {
		t.Fatal("el token de la API no puede valer en /mcp")
	}
	if _, f := e.svc.ParseAuthRequest(e.ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: app.ClientID, RedirectURI: redirect, Scope: "project.read",
		State: "s", CodeChallenge: challengeOf(verifier), CodeChallengeMethod: "S256",
		Resources: []string{"https://hub.example.com/mcp", "https://hub.example.com/api/v1"}}); f == nil {
		t.Fatal("un token no puede ser de los dos recursos")
	}
}
