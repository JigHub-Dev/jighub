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

// Un recado llega añadido al resultado de la herramienta que se estaba usando, una vez, y con el nombre del agente.
func TestRecadoLlegaConElResultado(t *testing.T) {
	ctx := context.Background()
	waiting, asked := true, ""
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == errandsInbox {
			asked, waiting = r.Header.Get(agentHeader), false
			_, _ = io.WriteString(w, `{"data":[{"notice":"RECADO de una persona: deja eso"}]}`)
			return
		}
		if waiting {
			w.Header().Set(errandsHeader, "1")
		}
		_, _ = io.WriteString(w, `{}`)
	})
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	srv := mcp.NewServer(&mcp.Implementation{Name: "jighub", Version: "test"}, nil)
	srv.AddReceivingMiddleware(s.deliverErrands)
	register(srv, s)
	ct, st := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	text := func() string {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "my_status", Arguments: map[string]any{"agent": "claude-1"}})
		if err != nil {
			t.Fatal(err)
		}
		var all strings.Builder
		for _, c := range res.Content {
			if x, ok := c.(*mcp.TextContent); ok {
				all.WriteString(x.Text)
			}
		}
		return all.String()
	}
	if out := text(); !strings.Contains(out, "deja eso") || asked != "claude-1" {
		t.Errorf("con un recado esperando: agente %q, %s", asked, out)
	}
	if out := text(); strings.Contains(out, "deja eso") {
		t.Errorf("se repite: %s", out)
	}
}
