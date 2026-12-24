package mcpsrv

import (
	"context"
	"net/http"
	"os"
	"regexp"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// La tabla de herramientas de docs/API.md es la del registro: ni falta ninguna ni sobra ninguna.
func TestDocsNombranTodasLasHerramientas(t *testing.T) {
	ctx := context.Background()
	srv := mcp.NewServer(&mcp.Implementation{Name: "jighub", Version: "test"}, nil)
	register(srv, &session{d: Deps{IssueImages: true, Sites: true, API: http.NotFoundHandler(),
		Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx})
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
	md, err := os.ReadFile("../../docs/API.md")
	if err != nil {
		t.Fatal(err)
	}
	notas, _ := os.ReadFile("../../docs/API-NOTAS.md") // internas: en la copia pública no están
	md = append(append(md, '\n'), notas...)
	named := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_0-9]+)` \\|").FindAllStringSubmatch(string(md), -1) {
		named[m[1]] = true
	}
	for _, tool := range list.Tools {
		if !named[tool.Name] {
			t.Errorf("%s no está en la tabla de docs/API.md", tool.Name)
		}
		delete(named, tool.Name)
	}
	for name := range named {
		t.Errorf("docs/API.md nombra %s, que no está registrada", name)
	}
}
