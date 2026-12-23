package mcpsrv

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// completeClient es un cliente de un servidor que completa sobre una API de mentira; asked guarda lo que se le pidió.
func completeClient(t *testing.T, f toolFilter, asked *[]string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	const projects = `{"data":[{"org":"acme","slug":"tienda"},{"org":"acme","slug":"web"},{"org":"tinta","slug":"cosas"},{"org":"zz","slug":"otro"}]}`
	answers := map[string]string{
		"/api/v1/orgs":               `{"data":[{"slug":"acme"},{"slug":"otra"}]}`,
		"/api/v1/projects":           projects,
		"/api/v1/orgs/acme/projects": `{"data":[{"org":"acme","slug":"tienda"},{"org":"acme","slug":"web"}]}`,
		"/api/v1/projects/acme/tienda/files": `{"total":5,"files":[{"path":"internal/a.go"},{"path":"docs/guía uno.md"},` +
			`{"path":"in\u202Eoculto.go"},{"path":"in\nroto.go"}]}`,
		"/api/v1/projects/acme/tienda/issues":     `{"data":[{"number":12},{"number":3},{"number":1}],"next_cursor":"x"}`,
		"/api/v1/projects/acme/tienda/proposals":  `{"data":[{"number":7},{"number":2}]}`,
		"/api/v1/projects/acme/tienda/wiki/pages": `{"data":[{"slug":"guia"},{"slug":"inicio"}]}`,
		"/api/v1/projects/acme/tienda/changes":    `{"data":[{"tx":14,"parent":13},{"tx":2,"parent":1},{"tx":1,"parent":0}]}`,
	}
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		body := answers[r.URL.Path]
		switch {
		case r.URL.Path == "/api/v1/orgs/cerrada/projects":
			w.WriteHeader(http.StatusForbidden)
			body = `{"error":{"code":"insufficient_scope","message":"A tu token le falta project.read."}}`
		case body == "":
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":{"code":"not_found","message":"No existe."}}`
		}
		_, _ = io.WriteString(w, body)
	})
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	srv := newServer(&mcp.Implementation{Name: "jighub", Version: "test"}, &mcp.ServerOptions{CompletionHandler: s.completion(f)})
	register(srv, s)
	ct, st := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestCompletarPlantillas(t *testing.T) {
	var asked []string
	cs := completeClient(t, toolFilter{}, &asked)
	both := map[string]string{"org": "acme", "proyecto": "tienda"}
	for _, c := range []struct {
		kind, variable, name, value string
		given                       map[string]string
		asks                        string // "": no se pide nada
		want                        []string
		more                        bool
	}{
		{"issue", "{numero}", "org", "AC", nil, "GET /api/v1/orgs?limit=100", []string{"acme"}, false},
		{"wiki", "{pagina}", "proyecto", "ti", map[string]string{"org": "acme"}, "GET /api/v1/orgs/acme/projects?limit=100&q=ti", []string{"tienda"}, false},
		{"wiki", "{pagina}", "proyecto", "ti", nil, "", nil, false},
		{"wiki", "{pagina}", "proyecto", "", map[string]string{"org": "a/b"}, "", nil, false},
		{"wiki", "{pagina}", "proyecto", "", map[string]string{"org": ".."}, "", nil, false},
		{"archivo", "{+ruta}", "ruta", "in", both, "GET /api/v1/projects/acme/tienda/files?limit=100&q=in", []string{"internal/a.go", "docs/guía uno.md"}, true},
		{"archivo", "{+ruta}", "ruta", " i ", both, "", nil, false},
		{"archivo", "{+ruta}", "ruta", "in", map[string]string{"org": "acme"}, "", nil, false},
		{"issue", "{numero}", "numero", "1", both, "GET /api/v1/projects/acme/tienda/issues?q=&limit=100", []string{"12", "1"}, true},
		{"issue", "{numero}", "numero", "0", both, "", nil, false},
		{"issue", "{numero}", "numero", "tres", both, "", nil, false},
		{"propuesta", "{numero}", "numero", "", both, "GET /api/v1/projects/acme/tienda/proposals?state=all&limit=100", []string{"7", "2"}, false},
		{"wiki", "{pagina}", "pagina", "GU", both, "GET /api/v1/projects/acme/tienda/wiki/pages?limit=100", []string{"guia"}, false},
		{"cambio", "{n}", "n", "1", both, "GET /api/v1/projects/acme/tienda/changes?limit=100", []string{"14", "1"}, false},
		// La variable de otra plantilla no se completa.
		{"wiki", "{pagina}", "numero", "", both, "", nil, false},
	} {
		asked = nil
		uri := "jighub://{org}/{proyecto}/" + c.kind + "/" + c.variable
		res, err := cs.Complete(context.Background(), &mcp.CompleteParams{
			Ref:      &mcp.CompleteReference{Type: "ref/resource", URI: uri},
			Argument: mcp.CompleteParamsArgument{Name: c.name, Value: c.value},
			Context:  &mcp.CompleteContext{Arguments: c.given},
		})
		if err != nil {
			t.Errorf("%s %s=%q: %v", c.kind, c.name, c.value, err)
			continue
		}
		var want []string
		if c.asks != "" {
			want = []string{c.asks}
		}
		if !slices.Equal(asked, want) {
			t.Errorf("%s %s=%q pidió %v, quería %v", c.kind, c.name, c.value, asked, want)
		}
		if got := res.Completion; !slices.Equal(got.Values, c.want) || got.HasMore != c.more {
			t.Errorf("%s %s=%q: %q (más: %v), quería %q (más: %v)", c.kind, c.name, c.value, got.Values, got.HasMore, c.want, c.more)
		}
	}
}

func TestCompletarProyectoDeUnPrompt(t *testing.T) {
	for _, c := range []struct {
		filter              toolFilter
		prompt, value, asks string
		want                []string
	}{
		{toolFilter{}, "empezar", "ti", "GET /api/v1/projects?limit=100", []string{"acme/tienda", "tinta/cosas"}},
		{toolFilter{}, "empezar", "acme/t", "GET /api/v1/orgs/acme/projects?limit=100&q=t", []string{"acme/tienda"}},
		// Lo que no se ve o no se puede leer no se sugiere ni es un error.
		{toolFilter{}, "empezar", "secreta/", "GET /api/v1/orgs/secreta/projects?limit=100", nil},
		{toolFilter{}, "empezar", "cerrada/", "GET /api/v1/orgs/cerrada/projects?limit=100", nil},
		{toolFilter{}, "no_existe", "ac", "", nil},
		// Un prompt que la conexión no ofrece no se completa.
		{toolFilter{readOnly: true}, "trabajar_cola", "ac", "", nil},
	} {
		var asked []string
		cs := completeClient(t, c.filter, &asked)
		res, err := cs.Complete(context.Background(), &mcp.CompleteParams{
			Ref:      &mcp.CompleteReference{Type: "ref/prompt", Name: c.prompt},
			Argument: mcp.CompleteParamsArgument{Name: "project", Value: c.value},
		})
		if err != nil {
			t.Errorf("%s %q: %v", c.prompt, c.value, err)
			continue
		}
		var want []string
		if c.asks != "" {
			want = []string{c.asks}
		}
		if !slices.Equal(asked, want) {
			t.Errorf("%s %q pidió %v, quería %v", c.prompt, c.value, asked, want)
		}
		if !slices.Equal(res.Completion.Values, c.want) {
			t.Errorf("%s %q: %q, quería %q", c.prompt, c.value, res.Completion.Values, c.want)
		}
	}
}

// Por /mcp: se anuncia la capacidad y lo que la API apartó para contestar se suelta al acabar la petición, como en una
// herramienta.
func TestCompletarSueltaLoApartado(t *testing.T) {
	released := make(chan struct{})
	ts := httptest.NewServer(New(Deps{
		Authenticate: func(context.Context, string, string) (tokens.Principal, error) { return tokens.Principal{}, nil },
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
		API: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.(interface{ Keep(func()) }).Keep(func() { close(released) })
			_, _ = io.WriteString(w, `{"data":[{"slug":"acme"}]}`)
		}),
		Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx },
		Version:  "test",
	}))
	t.Cleanup(ts.Close)
	cs := filteredClient(t, ts, "")
	if cs.InitializeResult().Capabilities.Completions == nil {
		t.Fatal("no anuncia completions")
	}
	res, err := cs.Complete(context.Background(), &mcp.CompleteParams{
		Ref:      &mcp.CompleteReference{Type: "ref/resource", URI: "jighub://{org}/{proyecto}/issue/{numero}"},
		Argument: mcp.CompleteParamsArgument{Name: "org", Value: ""},
	})
	if err != nil || !slices.Equal(res.Completion.Values, []string{"acme"}) {
		t.Fatalf("%+v %v", res, err)
	}
	select {
	case <-released:
	case <-time.After(5 * time.Second):
		t.Fatal("no soltó lo apartado")
	}
}
