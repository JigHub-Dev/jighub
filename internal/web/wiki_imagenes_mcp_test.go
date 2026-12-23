package web_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Un agente ve una imagen de la wiki con wiki_images e id (GET …/wiki/images/{id}); una oculta no sale.
func TestWikiImagenPorMCP(t *testing.T) {
	ctx := context.Background()
	w := newWikiEnv(t)
	token := w.as(w.carla).newToken(t, "agente", "project.land", "project.read")
	ts := httptest.NewServer(w.h)
	t.Cleanup(ts.Close)
	s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	call := func(name string, args map[string]any) (*mcp.ImageContent, string, bool) {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var img *mcp.ImageContent
		var said strings.Builder
		for _, c := range res.Content {
			switch c := c.(type) {
			case *mcp.ImageContent:
				img = c
			case *mcp.TextContent:
				said.WriteString(c.Text)
			}
		}
		return img, said.String(), res.IsError
	}
	const project = "equipo/jig"
	if _, said, bad := call("wiki_upload_image", map[string]any{"project": project, "name": "foto", "content_base64": base64.StdEncoding.EncodeToString(photo(t))}); bad {
		t.Fatalf("subir: %s", said)
	}
	id := w.text(t, `SELECT id::text FROM wiki_images`)
	args := map[string]any{"project": project, "id": id}
	if img, said, bad := call("wiki_images", args); bad || img == nil || len(img.Data) == 0 || !strings.HasPrefix(img.MIMEType, "image/") || !strings.Contains(said, "contenido ajeno") {
		t.Fatalf("ver: %s", said)
	}
	w.sql(t, `UPDATE wiki_images SET hidden_at = now() WHERE id = $1`, id)
	if img, said, bad := call("wiki_images", args); !bad || img != nil {
		t.Errorf("oculta y se entregó: %s", said)
	}
}
