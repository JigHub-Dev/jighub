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

// comment con path y sin line pide el archivo entero: la llamada no lleva line ni side.
func TestComentarUnArchivoEntero(t *testing.T) {
	ctx := context.Background()
	var sent string
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		sent = strings.TrimSpace(r.Method + " " + r.URL.Path + " " + string(b))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"ab-1"}`)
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
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "comment", Arguments: map[string]any{"project": "a/b", "proposal": 2, "path": "a.go", "body": "hola"}})
	if err != nil || res.IsError {
		t.Fatalf("comment: %v %+v", err, res)
	}
	if want := `POST /api/v1/projects/a/b/proposals/2/comments {"body":"hola","path":"a.go"}`; sent != want {
		t.Fatalf("pidió %q", sent)
	}
}
