package mcpsrv

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// maxListBytes es el tope de la respuesta de tools/list con todo anunciado. Si se pasa, acorta lo que se anuncia (una
// descripción, un campo que se repite en saidOnce) antes de subirlo.
const maxListBytes = 440_000

func TestLaListaDeHerramientasTieneTope(t *testing.T) {
	ts := httptest.NewServer(New(Deps{
		Authenticate: func(context.Context, string, string) (tokens.Principal, error) { return tokens.Principal{}, nil },
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
		API:          http.NotFoundHandler(),
		Internal:     func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx },
		Version:      "test", IssueImages: true, Sites: true,
	}))
	t.Cleanup(ts.Close)
	list := func(query string) string {
		r, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp"+query, strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		res, err := (&http.Client{Transport: withToken{}}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatal(res.StatusCode, err, string(body))
		}
		return string(body)
	}

	whole, err := json.Marshal(allTools(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("sin recortar: %d bytes", len(whole))
	first := list("")
	t.Logf("tools/list: %d bytes, %d herramientas", len(first), strings.Count(first, `"inputSchema":`))
	for _, set := range ToolsetNames() {
		t.Logf("toolsets=%s: %d bytes", set, len(list("?toolsets="+set)))
	}
	if got := strings.Count(first, `"inputSchema":`); got != len(allTools(t)) {
		t.Errorf("se anuncian %d herramientas de %d", got, len(allTools(t)))
	}
	if len(first) > maxListBytes {
		t.Errorf("tools/list pesa %d bytes; el tope es %d", len(first), maxListBytes)
	}
	// La primera respuesta y la guardada son la misma, ya recortada.
	if second := list(""); second != first {
		t.Errorf("la lista guardada (%d bytes) no es la primera (%d)", len(second), len(first))
	}
	for _, spare := range []string{`"additionalProperties":false`, `"org/proyecto"`, `["null",`} {
		if strings.Contains(first, spare) {
			t.Errorf("tools/list sigue llevando %s", spare)
		}
	}

	// Recortar lo anunciado no cambia lo que se admite, y lo que ya no se repite lo dicen las instrucciones.
	cs := filteredClient(t, ts, "")
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "open_issue", Arguments: map[string]any{"project": "a/b", "title": "x", "nada": 1}})
	if err != nil || !res.IsError || !strings.Contains(res.Content[0].(*mcp.TextContent).Text, "«nada» no existe") {
		t.Errorf("un argumento de más ya no se rechaza: %v %+v", err, res)
	}
	said := cs.InitializeResult().Instructions
	for _, want := range []string{"/mcp?toolsets=codigo,issues", "raw=true", "idempotency_key"} {
		if !strings.Contains(said, want) {
			t.Errorf("las instrucciones no dicen %s", want)
		}
	}
	for name, tool := range toolNames(t, cs) {
		if tool.Title == "" || tool.Annotations.OpenWorldHint == nil || (!tool.Annotations.ReadOnlyHint && tool.Annotations.DestructiveHint == nil) {
			t.Errorf("%s: faltan el título o las anotaciones", name)
		}
	}
}
