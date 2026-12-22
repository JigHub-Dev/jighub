package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// Cada herramienta de /mcp, con las rutas de la API que usa para escribir. /mcp no tiene permisos propios: pide lo que pida
// la ruta (api/permisos_test.go). Una herramienta nueva no pasa hasta que aparezca aquí, y una de solo lectura no escribe.
var herramientas = map[string]struct {
	args    []map[string]any
	escribe []string
}{
	"my_work":         {args: []map[string]any{{}}},
	"issue_templates": {args: []map[string]any{{"project": "a/b"}}},
	"get_issue":       {args: []map[string]any{{"project": "a/b", "number": 1}}},
	"trunk_status":    {args: []map[string]any{{"project": "a/b"}, {"project": "a/b", "change": 3}}},
	"get_review":      {args: []map[string]any{{"project": "a/b", "change": 3}, {"project": "a/b", "proposal": 2, "path": "x"}}},
	"open_issue":      {[]map[string]any{{"project": "a/b", "title": "t"}}, []string{"POST /api/v1/projects/a/b/issues"}},
	"comment": {[]map[string]any{{"project": "a/b", "body": "x", "issue": 1}, {"project": "a/b", "body": "x", "proposal": 2}, {"project": "a/b", "body": "x", "change": 3}},
		[]string{"POST /api/v1/projects/a/b/issues/1/comments", "POST /api/v1/projects/a/b/proposals/2/comments", "POST /api/v1/projects/a/b/changes/3/comments"}},
	"answer_review": {[]map[string]any{{"project": "a/b", "change": 3, "verdict": "ok"}, {"project": "a/b", "change": 3, "verdict": "resolve", "body": "x", "review_id": "r"}},
		[]string{"POST /api/v1/projects/a/b/changes/3/reviews", "POST /api/v1/projects/a/b/reviews/r/resolve"}},
	"propose_change": {[]map[string]any{{"project": "a/b", "title": "t", "base_tx": 1, "patch": "p"}, {"project": "a/b", "title": "t", "base_tx": 1, "patch": "p", "proposal": 2, "version": 1}, {"project": "a/b", "title": "t", "proposal": 2}},
		[]string{"POST /api/v1/projects/a/b/proposals", "POST /api/v1/projects/a/b/proposals/2/versions", "PATCH /api/v1/projects/a/b/proposals/2"}},
}

func TestCadaHerramientaDeclaraLoQueEscribe(t *testing.T) {
	ctx := context.Background()
	var wrote []string
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			wrote = append(wrote, r.Method+" "+r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{}`)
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
	list, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Tools) != len(herramientas) {
		t.Errorf("hay %d herramientas y la tabla tiene %d", len(list.Tools), len(herramientas))
	}
	for _, tool := range list.Tools {
		h, known := herramientas[tool.Name]
		if !known {
			t.Errorf("%s no está en la tabla", tool.Name)
			continue
		}
		if tool.Annotations.ReadOnlyHint != (len(h.escribe) == 0) {
			t.Errorf("%s: ReadOnlyHint=%v y la tabla dice que escribe en %v", tool.Name, tool.Annotations.ReadOnlyHint, h.escribe)
		}
		wrote = nil
		for _, args := range h.args {
			// La API falsa contesta vacío: lo que importa es lo que la herramienta intenta escribir, no lo que responde.
			if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: args}); err != nil {
				t.Errorf("%s: %v", tool.Name, err)
			}
		}
		if !slices.Equal(wrote, h.escribe) {
			t.Errorf("%s escribe en %v; la tabla dice %v", tool.Name, wrote, h.escribe)
		}
	}
}
