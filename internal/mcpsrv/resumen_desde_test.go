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

// get_review con summary y since pide el resumen de ese tramo y dice de qué versión a cuál es, y qué archivo mezcla el tronco.
func TestGetReviewResumenDesdeUnaVersion(t *testing.T) {
	ctx := context.Background()
	var asked string
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"proposal":2,"version":3,"since":1,"files_total":1,"added":1,"removed":0,"risks":{},`+
			`"files":[{"path":"a.go","op":"modify","added":1,"removed":0,"mixed":true,"risks":[],"definitions":[{"what":"added","name":"B","kind":"func","line":5}]}]}`)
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
	call := func(args map[string]any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "get_review", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, part := range res.Content {
			if tc, ok := part.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}
	out, failed := call(map[string]any{"project": "a/b", "proposal": 2, "summary": true, "since": "review"})
	if failed || asked != "/api/v1/projects/a/b/proposals/2/review-summary?since=review" {
		t.Fatalf("pidió %q: %s", asked, out)
	}
	for _, want := range []string{"de la versión 1 a la 3", "el tronco también lo cambió", "B:5", "get_review con since y path"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	if out, failed := call(map[string]any{"project": "a/b", "change": 3, "summary": true, "since": "1"}); !failed {
		t.Errorf("since sin proposal: %s", out)
	}
}
