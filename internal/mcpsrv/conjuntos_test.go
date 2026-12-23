package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// allTools es lo que anuncia un servidor con todo encendido y sin recortar.
func allTools(t *testing.T) []*mcp.Tool {
	t.Helper()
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
	t.Cleanup(func() { _ = cs.Close() })
	var out []*mcp.Tool
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tool)
	}
	return out
}

// Toda herramienta registrada está en un conjunto y en uno solo, y el reparto no nombra ninguna que no exista.
func TestTodaHerramientaTieneConjunto(t *testing.T) {
	where := map[string]string{}
	for _, set := range toolsets {
		for _, name := range set.tools {
			if other, ok := where[name]; ok {
				t.Errorf("%s está en %s y en %s", name, other, set.name)
			}
			where[name] = set.name
		}
	}
	for _, tool := range allTools(t) {
		if where[tool.Name] == "" {
			t.Errorf("%s no tiene conjunto: añádela a toolsets en conjuntos.go", tool.Name)
		}
		delete(where, tool.Name)
	}
	for name, set := range where {
		t.Errorf("el conjunto %s nombra %s, que no está registrada", set, name)
	}
}

func TestDestructivas(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range allTools(t) {
		seen[tool.Name] = true
		hint := tool.Annotations.DestructiveHint
		if hint == nil || *hint != destructiveTools[tool.Name] {
			t.Errorf("%s: DestructiveHint no es el de destructiveTools", tool.Name)
		}
		if destructiveTools[tool.Name] && tool.Annotations.ReadOnlyHint {
			t.Errorf("%s es de lectura y está en destructiveTools", tool.Name)
		}
		for _, prefix := range []string{"delete_", "remove_", "revert_"} {
			if strings.HasPrefix(tool.Name, prefix) && !destructiveTools[tool.Name] {
				t.Errorf("%s falta en destructiveTools (conjuntos.go)", tool.Name)
			}
		}
	}
	for name := range destructiveTools {
		if !seen[name] {
			t.Errorf("destructiveTools nombra %s, que no está registrada", name)
		}
	}
}

type withToken struct{}

func (withToken) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer t")
	return http.DefaultTransport.RoundTrip(r)
}

func filterServer(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(New(Deps{
		Authenticate: func(context.Context, string, string) (tokens.Principal, error) { return tokens.Principal{}, nil },
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
		API:          http.NotFoundHandler(),
		Internal:     func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx },
		Version:      "test",
	}))
	t.Cleanup(ts.Close)
	return ts
}

func filteredClient(t *testing.T, ts *httptest.Server, query string) *mcp.ClientSession {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp" + query, HTTPClient: &http.Client{Transport: withToken{}}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func toolNames(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	out := map[string]*mcp.Tool{}
	for tool, err := range cs.Tools(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		out[tool.Name] = tool
	}
	return out
}

func promptNames(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()
	var out []string
	for p, err := range cs.Prompts(context.Background(), nil) {
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p.Name)
	}
	slices.Sort(out)
	return out
}

func TestToolsetsYSoloLectura(t *testing.T) {
	ts := filterServer(t)

	all := toolNames(t, filteredClient(t, ts, ""))
	if all["wiki_write"] == nil || all["merge_proposal"] == nil {
		t.Fatalf("sin recortar faltan herramientas: hay %d", len(all))
	}

	wiki := filteredClient(t, ts, "?toolsets=wiki")
	got := toolNames(t, wiki)
	for _, name := range []string{"wiki_write", "wiki_read", "my_work", "ask_question", "get_answer", "can_land"} {
		if got[name] == nil {
			t.Errorf("toolsets=wiki: falta %s", name)
		}
	}
	for _, name := range []string{"merge_proposal", "open_issue", "read_file"} {
		if got[name] != nil {
			t.Errorf("toolsets=wiki: sobra %s", name)
		}
	}
	if res, err := wiki.CallTool(context.Background(), &mcp.CallToolParams{Name: "open_issue", Arguments: map[string]any{"project": "a/b", "title": "x"}}); err == nil && !res.IsError {
		t.Error("toolsets=wiki dejó llamar a open_issue")
	}

	ro := toolNames(t, filteredClient(t, ts, "?readonly=1"))
	if ro["wiki_read"] == nil || ro["my_work"] == nil || ro["wiki_write"] != nil || ro["ask_question"] != nil {
		t.Error("readonly=1 no deja solo las de lectura")
	}
	for name, tool := range ro {
		if !tool.Annotations.ReadOnlyHint {
			t.Errorf("readonly=1 anuncia %s, que escribe", name)
		}
	}

	both := toolNames(t, filteredClient(t, ts, "?toolsets=wiki,issues&readonly=1"))
	if both["wiki_read"] == nil || both["get_issue"] == nil || both["open_issue"] != nil || both["read_file"] != nil {
		t.Error("toolsets y readonly juntos no se cruzan")
	}
}

func TestToolsetDesconocido(t *testing.T) {
	ts := filterServer(t)
	for _, query := range []string{"?toolsets=nada", "?toolsets=wiki,nada", "?toolsets=", "?readonly=si"} {
		r, err := http.NewRequest(http.MethodPost, ts.URL+"/mcp"+query, strings.NewReader(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		res, err := (&http.Client{Transport: withToken{}}).Do(r)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		_ = res.Body.Close()
		if res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d %s", query, res.StatusCode, body)
		}
		if strings.Contains(query, "toolsets") && !strings.Contains(string(body), strings.Join(ToolsetNames(), ", ")) {
			t.Errorf("%s: no dice qué conjuntos hay: %s", query, body)
		}
	}
}

func TestPrompts(t *testing.T) {
	ts := filterServer(t)
	cs := filteredClient(t, ts, "")
	if got, want := promptNames(t, cs), []string{"aportar_ajeno", "atender_rojo", "empezar", "investigar", "orquestar_enjambre", "preparar_version", "revisar_pendiente", "trabajar_cola"}; !slices.Equal(got, want) {
		t.Fatalf("prompts: %v", got)
	}
	res, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: "trabajar_cola", Arguments: map[string]string{"project": "acme/web"}})
	if err != nil {
		t.Fatal(err)
	}
	if text, ok := res.Messages[0].Content.(*mcp.TextContent); !ok || !strings.Contains(text.Text, "acme/web") {
		t.Errorf("trabajar_cola no nombra el proyecto: %+v", res.Messages[0].Content)
	}
	// Solo se ofrece lo que la conexión puede cumplir.
	if got, want := promptNames(t, filteredClient(t, ts, "?toolsets=revision")), []string{"empezar", "revisar_pendiente"}; !slices.Equal(got, want) {
		t.Errorf("toolsets=revision: prompts %v", got)
	}
	if got, want := promptNames(t, filteredClient(t, ts, "?toolsets=codigo")), []string{"empezar", "investigar"}; !slices.Equal(got, want) {
		t.Errorf("toolsets=codigo: prompts %v", got)
	}
	// En solo lectura quedan los que no escriben.
	if got, want := promptNames(t, filteredClient(t, ts, "?readonly=1")), []string{"empezar", "investigar", "revisar_pendiente"}; !slices.Equal(got, want) {
		t.Errorf("readonly=1: prompts %v", got)
	}
	for _, name := range []string{"aportar_ajeno", "atender_rojo", "investigar"} {
		res, err := cs.GetPrompt(context.Background(), &mcp.GetPromptParams{Name: name, Arguments: map[string]string{"project": "acme/web"}})
		if err != nil {
			t.Fatal(err)
		}
		if text, ok := res.Messages[0].Content.(*mcp.TextContent); !ok || !strings.Contains(text.Text, "acme/web") {
			t.Errorf("%s no nombra el proyecto: %+v", name, res.Messages[0].Content)
		}
	}
	// Los prompts no nombran herramientas que no existen.
	all := toolNames(t, cs)
	for _, p := range prompts {
		for _, name := range p.needs {
			if all[name] == nil {
				t.Errorf("%s necesita %s, que no está registrada", p.name, name)
			}
		}
	}
}
