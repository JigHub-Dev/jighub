package mcpsrv

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// search_code no pasa de su tamaño, dice desde dónde seguir sin saltarse lo que no enseñó, y nombra lo que no se miró.
func TestSearchCodeDiceLoQueFalta(t *testing.T) {
	ctx := context.Background()
	line := map[string]any{"line": 1, "text": strings.Repeat("x", 200), "match": true}
	project := func(name string) map[string]any {
		lines := make([]map[string]any, 150) // unos 30 000 bytes
		for i := range lines {
			lines[i] = line
		}
		return map[string]any{"org": "a", "project": name, "tx": 3, "files": []map[string]any{{"path": "f.go", "matches": 150, "lines": lines}}}
	}
	fake := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"projects": []any{project("uno"), project("dos"), project("tres")},
			"unsearched": []map[string]any{{"org": "a", "project": "cuatro", "reason": "todavía no tiene índice de búsqueda"}},
			"searched":   3, "matches": 450, "next": "a/cuatro", "stopped": "time"})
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
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "search_code", Arguments: map[string]any{"query": "x"}})
	if err != nil {
		t.Fatal(err)
	}
	out := res.Content[0].(*mcp.TextContent).Text
	for _, want := range []string{"Al menos 450", "a/dos @3", `after="a/dos"`, "faltan por enseñar 1 proyectos", "- a/cuatro: todavía no tiene índice", "se acabó el tiempo"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(out, "a/tres @3") || len(out) > 2*searchOutput {
		t.Errorf("no se cortó: %d bytes", len(out))
	}
}
