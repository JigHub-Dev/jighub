package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/mcpsrv"
	"jighub/internal/tokens"
)

// quotaCall monta /mcp como en web/mcp.go y devuelve cómo llamar a una herramienta con el token.
func quotaCall(t *testing.T, f *fixture, token string) func(name string, args map[string]any) (string, bool) {
	t.Helper()
	srv := httptest.NewServer(mcpsrv.New(mcpsrv.Deps{
		Authenticate: f.tok.AuthenticateMCP,
		API:          f.h,
		Internal:     api.Internal,
		OncePerOrg:   api.OncePerOrg,
		Charge:       f.a.Charge,
		Origin:       "https://hub.example.com",
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
	}))
	t.Cleanup(srv.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: conToken(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return func(name string, args map[string]any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, x := range res.Content {
			if tc, ok := x.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}
}

// Una herramienta que lee muchas veces gasta una petición del cupo de la organización, no una por lectura.
func TestUnMensajeMCPGastaElCupoDeLaOrganizacionUnaVez(t *testing.T) {
	f := setup(t)
	f.a.SetOrgLimit(3)
	tok := f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead)
	call := quotaCall(t, f, tok)
	project := map[string]any{"project": "acme/abierto"}
	for range 2 {
		if out, failed := call("get_project", project); failed {
			t.Fatalf("dentro del cupo: %s", out)
		}
	}
	_, obj, _, _ := f.get("/api/v1/rate_limit", tok)
	resources, _ := obj["resources"].(map[string]any)
	orgs, _ := resources["organizations"].([]any)
	if len(orgs) != 1 || orgs[0].(map[string]any)["used"] != float64(2) {
		t.Fatalf("dos herramientas son dos peticiones: %v", orgs)
	}
	if code, _, _, _ := f.get("/api/v1/orgs/acme", tok); code != 200 {
		t.Fatalf("la tercera todavía cabe: %d", code)
	}
	if out, failed := call("get_project", project); !failed || !strings.Contains(out, "Tu organización pasó su límite") || !strings.Contains(out, "Espera ") {
		t.Errorf("sin cupo falla al empezar y dice cuándo volver: %v %s", failed, out)
	}
}

// En un lote cada lectura sigue gastando la suya, como por HTTP.
func TestLasLecturasJuntasPorMCPGastanUnaPorLectura(t *testing.T) {
	f := setup(t)
	f.a.SetBatchDispatch(f.a)
	f.a.SetOrgLimit(2)
	call := quotaCall(t, f, f.token(t, f.ana, f.ana, authz.OrgRead, authz.ProjectRead))
	out, failed := call("read_many", map[string]any{"reads": []string{"/projects/acme/abierto", "/projects/acme/abierto", "/projects/acme/abierto"}})
	if failed || strings.Count(out, "org_rate_limited") != 1 || !strings.Contains(out, "(429)") {
		t.Errorf("caben dos de tres: %v %s", failed, out)
	}
}
