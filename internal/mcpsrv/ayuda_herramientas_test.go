package mcpsrv

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// Ningún artículo de la ayuda nombra una herramienta MCP que no esté registrada. Se reconocen por la frase: lo que va detrás de
// «MCP» o «herramienta», salvo que siga « en `otra`» (entonces es un parámetro de esa otra).
func TestLaAyudaSoloNombraHerramientasQueExisten(t *testing.T) {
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
	// Parámetros que se nombran justo detrás de «MCP» sin decir de qué herramienta son.
	known := map[string]bool{"after": true, "from": true, "mode": true, "trunk": true}
	for _, tool := range list.Tools {
		known[tool.Name] = true
	}
	files, err := filepath.Glob("../web/ayuda/*.md")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "../../docs/GUIA-DE-GITHUB-A-JIGHUB.md", "../../docs/GUIA-AGENTE-JH.md")
	mention := regexp.MustCompile("(?:\\bMCP|\\b[Hh]erramientas?)(?:,| son| es|:)?\\s+((?:`[a-z][a-z0-9_]*`(?:(?:, | y | o )`[a-z][a-z0-9_]*`)*))")
	name := regexp.MustCompile("`([a-z0-9_]+)`")
	seen := 0
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			for _, at := range mention.FindAllStringSubmatchIndex(line, -1) {
				if strings.HasPrefix(line[at[1]:], " en `") {
					continue
				}
				for _, m := range name.FindAllStringSubmatch(line[at[2]:at[3]], -1) {
					seen++
					if !known[m[1]] {
						t.Errorf("%s:%d: no hay ninguna herramienta MCP %q", filepath.Base(file), i+1, m[1])
					}
				}
			}
		}
	}
	if seen < 100 {
		t.Errorf("se leyeron muy pocas herramientas (%d): revisa las expresiones", seen)
	}
}
