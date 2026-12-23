package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// Lo que una herramienta no puede callar: que la lista de revisiones sigue, que un reparo ya se cerró, que un @N es de otro
// proyecto y que el issue se transfirió.
func TestNiListasCortadasNiCambiosDeOtroProyectoSinDecirlo(t *testing.T) {
	ctx := context.Background()
	respuestas := map[string]string{
		"/api/v1/projects/a/b/changes/3":         `{"tx":3,"kind":"land"}`,
		"/api/v1/projects/a/b/changes/3/reviews": `{"data":[{"id":"r","state":"concern","open":false,"reviewer":"ana"}],"next_cursor":"x"}`,
		"/api/v1/projects/a/b/issues/1": `{"number":1,"state":"closed","moved_to":{"project":"c","number":7},
			"lands":[{"tx":12,"rel":"fixes","state":"closed","project":"otro"},{"tx":4,"rel":"refs","state":"pending"}]}`,
	}
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := respuestas[r.URL.Path]
		if body == "" {
			body = `{}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, body)
	})
	srv := mcp.NewServer(&mcp.Implementation{Name: "jighub", Version: "test"}, nil)
	register(srv, &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx})
	ct, st := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	for _, c := range []struct {
		tool  string
		args  map[string]any
		wants []string
	}{
		{"get_review", map[string]any{"project": "a/b", "change": 3}, []string{"reparo resuelto", `(hay más: repite con reviews_cursor="x")`}},
		{"get_issue", map[string]any{"project": "a/b", "number": 1}, []string{"Se transfirió a a/c#7", "a/otro@12 (fixes, cerrado)", "\n@4 (refs, pendiente)"}},
	} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: c.tool, Arguments: c.args})
		if err != nil {
			t.Fatalf("%s: %v", c.tool, err)
		}
		var b strings.Builder
		for _, part := range res.Content {
			if tc, ok := part.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		for _, w := range c.wants {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: falta %q en:\n%s", c.tool, w, b.String())
			}
		}
	}
}

// La llamada interna lleva el token para que la API pueda volver a validarlo con el cuerpo ya recibido.
func TestLaLlamadaInternaLlevaElToken(t *testing.T) {
	ctx := context.Background()
	var got string
	fake := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") })
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, c: caller{raw: newSecretToken("uno")}, req: ctx}
	if err := s.call(ctx, http.MethodGet, "/api/v1/projects", nil, nil); err != nil || got != "Bearer uno" {
		t.Fatalf("%q %v", got, err)
	}
}
