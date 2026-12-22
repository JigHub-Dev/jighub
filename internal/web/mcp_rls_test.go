package web_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/oauthsrv"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// En la nube /mcp autentica sin organización en el contexto. La política «exigir aprobación de aplicaciones» tiene que seguir
// valiendo en las llamadas internas, que reutilizan a quien se autenticó allí.
func TestMCPAplicacionSinAprobarConRLS(t *testing.T) {
	ctx := context.Background()
	admin := dbtest.Pool(t)
	app := dbtest.CloudPool(t, admin)
	cfg := config.Config{Mode: config.ModeCloud, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, DataDir: t.TempDir()}
	srv, err := web.New(rls.Maintenance(ctx, "prueba: arranque"), cfg, app, fakeJigd(t, t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(rls.Maintenance(ctx, "prueba: arranque"))
	q := store.New(admin)
	e := &env{srv: srv, h: srv.Handler(), q: q, pl: admin}
	org := mustOrg(t, e)
	if _, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	ana := e.addUser(t, "ana", "", false)
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	bea := e.addUser(t, "bea", "", false) // dueña de la aplicación, ajena a la organización
	owner := accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}
	oa := oauthsrv.New(admin, authz.New(q), cfg.BaseURL)
	if err := oa.SetRequireApproval(ctx, owner, org.ID, true); err != nil {
		t.Fatal(err)
	}

	const redirect = "https://app.example.com/callback"
	const verifier = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	third, _, err := oa.CreateApp(ctx, accounts.Caller{Actor: authz.ActorOf(bea), IP: "203.0.113.2"}, oauthsrv.Owner{UserID: bea.ID},
		oauthsrv.AppInput{Name: "Asistente", RedirectURIs: []string{redirect}, Scopes: []string{"project.read"}})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	resource := origin + "/mcp"
	challenge := sha256.Sum256([]byte(verifier))
	authReq, failed := oa.ParseAuthRequest(ctx, oauthsrv.AuthRequest{ResponseType: "code", ClientID: third.ClientID, RedirectURI: redirect, Scope: "project.read",
		State: "s", CodeChallenge: base64.RawURLEncoding.EncodeToString(challenge[:]), CodeChallengeMethod: "S256", Resources: []string{resource}})
	if failed != nil {
		t.Fatal(failed)
	}
	to, err := oa.Approve(ctx, owner, *authReq, oauthsrv.Selection{All: true})
	if err != nil {
		t.Fatal(err)
	}
	back, err := url.Parse(to)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.PostForm(ts.URL+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {back.Query().Get("code")},
		"client_id": {third.ClientID}, "redirect_uri": {redirect}, "code_verifier": {verifier}, "resource": {resource}})
	if err != nil {
		t.Fatal(err)
	}
	var grant struct {
		AccessToken string `json:"access_token"`
	}
	err = json.NewDecoder(res.Body).Decode(&grant)
	_ = res.Body.Close()
	if res.StatusCode != 200 || err != nil {
		t.Fatalf("canje: %d %v", res.StatusCode, err)
	}
	access := grant.AccessToken

	pat, _, err := tokens.New(admin, authz.New(q)).Create(ctx, owner, tokens.CreateInput{Owner: ana, Name: "siembra",
		Permissions: []authz.Action{authz.ProjectRead, authz.ProjectComment}})
	if err != nil {
		t.Fatal(err)
	}
	call := func(tok, name string, args map[string]any) (string, bool) {
		t.Helper()
		c := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil)
		s, err := c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(tok)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		got, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var b strings.Builder
		for _, c := range got.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), got.IsError
	}
	const title = "La clave del sótano"
	if out, bad := call(pat, "open_issue", map[string]any{"project": "equipo/jig", "title": title, "body": "Está bajo la maceta."}); bad {
		t.Fatalf("siembra: %s", out)
	}

	args := map[string]any{"project": "equipo/jig", "number": 1}
	if out, bad := call(access, "get_issue", args); !bad || strings.Contains(out, title) || strings.Contains(out, "maceta") {
		t.Errorf("la aplicación sin aprobar ve el proyecto: error=%v\n%s", bad, out)
	}
	if err := oa.ApproveForOrg(ctx, owner, org.ID, third.ClientID); err != nil {
		t.Fatal(err)
	}
	if out, bad := call(access, "get_issue", args); bad || !strings.Contains(out, title) {
		t.Errorf("aprobada, la aplicación tiene que ver el proyecto: error=%v\n%s", bad, out)
	}
}
