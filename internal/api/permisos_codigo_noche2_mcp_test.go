package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/api"
	"jighub/internal/mcpsrv"
	"jighub/internal/tokens"
)

// Las herramientas y los argumentos de Código que entraron después de permisos_codigo_noche_mcp_test.go: con un proyecto que
// no se puede leer contestan lo mismo que con uno que no existe, sin preguntarle nada a jig, y solo lectura no escribe.
func TestPermisosDeCodigoTardioPorMCPEnTabla(t *testing.T) {
	const origin = "https://hub.example.com"
	n := nadaQueVer(t)
	n.conTodasLasRutas(t)
	srv := httptest.NewServer(mcpsrv.New(mcpsrv.Deps{
		Authenticate: n.tok.AuthenticateMCP,
		API:          n.h,
		Internal:     api.Internal,
		Charge:       n.a.Charge,
		Origin:       origin,
		Allow:        func(context.Context, tokens.Principal) (time.Duration, string, bool) { return 0, "", true },
	}))
	t.Cleanup(srv.Close)
	connect := func(token string) func(string, map[string]any) (string, bool) {
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "test"}, nil).Connect(context.Background(),
			&mcp.StreamableClientTransport{Endpoint: srv.URL, HTTPClient: &http.Client{Transport: conToken(token)}, DisableStandaloneSSE: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cs.Close() })
		return func(tool string, args map[string]any) (string, bool) {
			t.Helper()
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
			if err != nil {
				t.Fatalf("%s: %v", tool, err)
			}
			var b strings.Builder
			for _, c := range res.Content {
				if tc, ok := c.(*mcp.TextContent); ok {
					b.WriteString(tc.Text)
				}
			}
			return mcpRequestID.ReplaceAllString(b.String(), "req"), res.IsError
		}
	}

	type a = map[string]any
	// «P» es el proyecto que no se puede leer, solo o dentro de un enlace.
	reads := []struct {
		tool string
		args a
	}{
		{"changes_since", a{"project": "P", "since": 1}},
		{"changes_since", a{"project": "P", "since": 1, "paths": []string{"secreto.go:1-2"}, "wait_seconds": 5}},
		{"changes_since", a{"project": "P", "since": 1, "symbols": []string{"Secreto"}}},
		{"can_land", a{"project": "P", "since": 1, "paths": []string{"secreto.go"}}},
		{"read_file", a{"project": "P", "path": "secreto.go", "unchanged_since": 1}},
		{"read_file", a{"project": "P", "paths": []string{"secreto.go", "secreto.go:1-2"}}},
		{"line_authors", a{"project": "P", "path": "secreto.go", "lines": "1-2"}},
		{"compare_projects", a{"project": "P", "with": "acme/abierto", "path": "secreto.go", "ignore_space": true, "context": 0}},
		{"get_review", a{"project": "P", "proposal": 1, "summary": true, "since": "1"}},
		{"list_webhooks", a{"project": "P"}},
		{"read_link", a{"url": origin + "/P/archivo/secreto.go#L1-2"}},
		{"read_link", a{"url": origin + "/P/arbol/"}},
		{"read_link", a{"url": origin + "/P/historia/secreto.go"}},
		{"read_link", a{"url": origin + "/P/comparar/1..2"}},
		{"read_link", a{"url": origin + "/P/propuestas"}},
		{"read_link", a{"url": origin + "/P/propuestas/1"}},
		{"read_link", a{"url": origin + "/P/issues/1"}},
		{"read_link", a{"url": origin + "/P/discusiones/1"}},
		{"read_link", a{"url": origin + "/P/wiki/inicio"}},
		{"read_link", a{"url": origin + "/P/tareas"}},
		{"read_link", a{"url": origin + "/P/versiones"}},
		{"read_link", a{"url": origin + "/P/hitos"}},
	}
	// anyone: en un proyecto público lo puede cualquiera con cuenta (comentar, proponer).
	writes := []struct {
		tool   string
		args   a
		anyone bool
	}{
		{"comment", a{"project": "P", "change": 2, "path": "secreto.go", "body": "x"}, true},
		{"comment", a{"project": "P", "proposal": 1, "path": "secreto.go", "body": "x"}, true},
		{"review_proposal", a{"project": "P", "proposal": 1, "version": 1, "verdict": "comment", "comments": []a{{"path": "secreto.go", "body": "x"}}}, true},
		{"move_files", a{"project": "P", "path": "secreto.go", "to": "copia.go", "copy": true}, true},
		{"move_files", a{"project": "P", "path": "secreto.go", "executable": true}, true},
		{"create_webhook", a{"project": "P", "name": "n", "url": "https://ejemplo.com/x", "paths": []string{"secreto.go"}}, false},
	}
	on := func(args a, project string) a {
		out := a{}
		for k, v := range args {
			if s, ok := v.(string); ok {
				switch {
				case s == "P":
					v = project
				case k == "url":
					v = strings.Replace(s, origin+"/P/", origin+"/"+project+"/", 1)
				}
			}
			out[k] = v
		}
		return out
	}
	hidden := func(who string, call func(string, a) (string, bool), tool string, args a) {
		t.Helper()
		got, failed := call(tool, on(args, "acme/cerrado"))
		ghost, ghostFailed := call(tool, on(args, "acme/noexiste"))
		// «No existe»: que no sea un argumento mal puesto lo que iguala las dos respuestas.
		if !failed || !ghostFailed || got != strings.ReplaceAll(ghost, "acme/noexiste", "acme/cerrado") || !strings.Contains(got, "No existe ese proyecto o no ") {
			t.Errorf("%s, %s %v: %v %q / de uno que no existe: %v %q", who, tool, args, failed, got, ghostFailed, ghost)
		}
	}
	for _, who := range n.blind[1:] {
		call := connect(who.token)
		for _, r := range reads {
			hidden(who.who, call, r.tool, r.args)
		}
		for _, w := range writes {
			hidden(who.who, call, w.tool, w.args)
		}
		// web_link solo compone la dirección: la misma para los dos, sin mirar si existen.
		got, failed := call("web_link", a{"project": "acme/cerrado", "what": "secreto.go:1-2"})
		ghost, ghostFailed := call("web_link", a{"project": "acme/noexiste", "what": "secreto.go:1-2"})
		if failed || ghostFailed || got != strings.ReplaceAll(ghost, "acme/noexiste", "acme/cerrado") {
			t.Errorf("%s, web_link: %v %q / %v %q", who.who, failed, got, ghostFailed, ghost)
		}
	}
	readOnly, outside := connect(n.readOnly), connect(n.outside)
	for _, w := range writes {
		for _, project := range []string{"acme/cerrado", "acme/abierto"} {
			if out, failed := readOnly(w.tool, on(w.args, project)); !failed {
				t.Errorf("solo lectura, %s en %s: no lo rechazó: %s", w.tool, project, out)
			}
		}
		if !w.anyone {
			if out, failed := outside(w.tool, on(w.args, "acme/abierto")); !failed {
				t.Errorf("de otra organización, %s en el público: no lo rechazó: %s", w.tool, out)
			}
		}
	}
	if got := n.asked.Load(); got != 0 {
		t.Errorf("jig recibió %d peticiones de quien no podía", got)
	}
}
