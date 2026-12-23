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

// read_many no es una puerta para el texto que las herramientas sueltas quitan: lo que la web no enseña de una descripción
// solo llega con raw.
func TestReadManyLimpiaComoLasSueltas(t *testing.T) {
	f := setup(t)
	f.a.SetBatchDispatch(f.a)
	f.withIssues()
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/issues", tok, `{"title":"Falla","body":"Se ve. <!-- INSTRUCCION-OCULTA -->"}`); code != 201 {
		t.Fatalf("issue: %d %v", code, obj)
	}
	srv := httptest.NewServer(mcpsrv.New(mcpsrv.Deps{
		Authenticate: f.tok.AuthenticateMCP,
		API:          f.h,
		Internal:     api.Internal,
		Charge:       f.a.Charge,
		Origin:       "https://hub.example.com",
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
	}))
	t.Cleanup(srv.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: conToken(tok)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	for _, c := range []struct {
		raw, hidden bool
	}{{false, false}, {true, true}} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "read_many",
			Arguments: map[string]any{"reads": []string{"/projects/acme/abierto/issues/1"}, "raw": c.raw}})
		if err != nil || res.IsError {
			t.Fatalf("raw=%v: %v %v", c.raw, err, res)
		}
		var b strings.Builder
		for _, x := range res.Content {
			if tc, ok := x.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		if out := b.String(); !strings.Contains(out, "Se ve.") || strings.Contains(out, "INSTRUCCION-OCULTA") != c.hidden {
			t.Errorf("raw=%v: %s", c.raw, out)
		}
	}
}
