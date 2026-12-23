package mcpsrv

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/tokens"
)

// resourceClient es un cliente conectado a un servidor con recursos sobre una API de mentira; asked guarda lo que se le pidió.
func resourceClient(t *testing.T, answers map[string]string, asked *[]string) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	fake := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = append(*asked, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		body := answers[r.URL.Path]
		switch {
		case r.URL.Path == "/api/v1/projects/a/secreto/issues/1":
			w.WriteHeader(http.StatusForbidden)
			body = `{"error":{"code":"insufficient_scope","message":"A tu token le falta project.read."}}`
		case body == "" && strings.Contains(r.URL.Path, "/a/b/"):
			body = `{}`
		case body == "":
			w.WriteHeader(http.StatusNotFound)
			body = `{"error":{"code":"not_found","message":"No existe."}}`
		}
		_, _ = io.WriteString(w, body)
	})
	s := &session{d: Deps{API: fake, Internal: func(ctx context.Context, _ tokens.Principal, _ string) context.Context { return ctx }}, req: ctx}
	srv := mcp.NewServer(&mcp.Implementation{Name: "jighub", Version: "test"}, nil)
	registerResources(srv, s)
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

func TestRecursosQueSeAnuncian(t *testing.T) {
	ctx := context.Background()
	var asked []string
	cs := resourceClient(t, nil, &asked)
	list, err := cs.ListResources(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var uris []string
	for _, r := range list.Resources {
		uris = append(uris, r.URI)
	}
	slices.Sort(uris)
	if want := []string{"jighub://mi-trabajo", "jighub://por-revisar"}; !slices.Equal(uris, want) {
		t.Errorf("recursos: %v, quería %v", uris, want)
	}
	tmpl, err := cs.ListResourceTemplates(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	uris = nil
	for _, r := range tmpl.ResourceTemplates {
		uris = append(uris, r.URITemplate)
	}
	slices.Sort(uris)
	want := []string{
		"jighub://{org}/{proyecto}/archivo/{+ruta}",
		"jighub://{org}/{proyecto}/cambio/{n}",
		"jighub://{org}/{proyecto}/issue/{numero}",
		"jighub://{org}/{proyecto}/propuesta/{numero}",
		"jighub://{org}/{proyecto}/wiki/{pagina}",
	}
	if !slices.Equal(uris, want) {
		t.Errorf("plantillas: %v, quería %v", uris, want)
	}
	if len(asked) != 0 {
		t.Errorf("listar no llama a la API: %v", asked)
	}
}

// Cada recurso lee por la ruta de su herramienta y lo que escribió otra persona sale entre las marcas.
func TestRecursosLeenPorLaAPI(t *testing.T) {
	ctx := context.Background()
	const autor = `{"handle":"zzautor","kind":"person"}`
	answers := map[string]string{
		"/api/v1/projects/a/b/file":            `{"path":"docs/guía uno.txt","tx":7,"size":9,"content":"zzarchivo\n"}`,
		"/api/v1/projects/a/b/issues/3":        `{"number":3,"title":"zzissue","kind":"bug","state":"open","author":` + autor + `,"body":"zzcuerpo"}`,
		"/api/v1/projects/a/b/proposals/2":     `{"number":2,"title":"zzpropuesta","state":"open","version":1,"author":"zzautor","body":"zzcuerpo"}`,
		"/api/v1/projects/a/b/wiki/pages/guia": `{"id":"p","slug":"guia","title":"zzpagina","body":"zzwiki","rev":1,"by":"zzautor","by_kind":"person"}`,
		"/api/v1/projects/a/b/changes/4":       `{"tx":4,"kind":"land","agent":"zzagente","motive":"zzmotivo","review":"ok"}`,
		"/api/v1/user":                         `{"handle":"ana","kind":"person"}`,
		"/api/v1/user/review-queue":            `{"items":[]}`,
	}
	var asked []string
	cs := resourceClient(t, answers, &asked)
	for _, c := range []struct{ uri, asks, wants string }{
		{"jighub://a/b/archivo/docs/gu%C3%ADa%20uno.txt", "GET /api/v1/projects/a/b/file?path=docs%2Fgu%C3%ADa+uno.txt", "zzarchivo"},
		// Tal cual, con espacios y tildes, lee lo mismo.
		{"jighub://a/b/archivo/docs/guía uno.txt", "GET /api/v1/projects/a/b/file?path=docs%2Fgu%C3%ADa+uno.txt", "zzarchivo"},
		{"jighub://a/b/issue/3", "GET /api/v1/projects/a/b/issues/3?limit=100", "zzissue zzcuerpo"},
		{"jighub://a/b/propuesta/2", "GET /api/v1/projects/a/b/proposals/2", "zzpropuesta zzcuerpo"},
		{"jighub://a/b/wiki/guia", "GET /api/v1/projects/a/b/wiki/pages/guia", "zzpagina zzwiki"},
		{"jighub://a/b/cambio/4", "GET /api/v1/projects/a/b/changes/4?limit=40", "zzagente zzmotivo"},
		{"jighub://mi-trabajo", "GET /api/v1/user", "ana"},
		{"jighub://por-revisar", "GET /api/v1/user/review-queue", ""},
	} {
		asked = nil
		res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: c.uri})
		if err != nil {
			t.Errorf("%s: %v", c.uri, err)
			continue
		}
		if len(res.Contents) != 1 || res.Contents[0].URI != c.uri || res.Contents[0].MIMEType != "text/plain" || res.Contents[0].Blob != nil {
			t.Errorf("%s: contenido %+v", c.uri, res.Contents)
			continue
		}
		if !slices.Contains(asked, c.asks) {
			t.Errorf("%s pidió %v, quería %q", c.uri, asked, c.asks)
		}
		out := res.Contents[0].Text
		outside := sellado.ReplaceAllString(out, "")
		for _, w := range strings.Fields(c.wants) {
			if !strings.Contains(out, w) {
				t.Errorf("%s: falta %q en:\n%s", c.uri, w, out)
			}
			if strings.HasPrefix(w, "zz") && strings.Contains(outside, w) {
				t.Errorf("%s: %q fuera de las marcas:\n%s", c.uri, w, out)
			}
		}
	}
}

func TestRecursosTopesYBinarios(t *testing.T) {
	ctx := context.Background()
	answers := map[string]string{
		"/api/v1/projects/a/largo/file": `{"path":"l.txt","tx":7,"size":90000,"content":"` + strings.Repeat(strings.Repeat("x", 99)+`\n`, 900) + `"}`,
		"/api/v1/projects/a/bin/file":   `{"path":"b.bin","tx":7,"size":3,"encoding":"base64","content":"enpiaW5hcmlv"}`,
	}
	var asked []string
	cs := resourceClient(t, answers, &asked)
	read := func(uri string) string {
		t.Helper()
		res, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("%s: %v", uri, err)
		}
		return res.Contents[0].Text
	}
	if out := read("jighub://a/largo/archivo/l.txt"); len(out) > textHistoryOutput+2_000 || !strings.Contains(out, "Sigue con offset=") {
		t.Errorf("archivo largo sin cortar: %d bytes", len(out))
	}
	if out := read("jighub://a/bin/archivo/b.bin"); strings.Contains(out, "enpiaW5hcmlv") || !strings.Contains(out, "binario") {
		t.Errorf("binario:\n%s", out)
	}
}

// Lo que no se ve contesta igual que lo que no existe, y una dirección imposible no llega a la API.
func TestRecursosNoEncontrados(t *testing.T) {
	ctx := context.Background()
	var asked []string
	cs := resourceClient(t, nil, &asked)
	for _, c := range []struct {
		uri    string
		called bool
	}{
		{"jighub://a/oculto/issue/1", true},
		{"jighub://a/noexiste/archivo/x", true},
		{"jighub://a/noexiste/wiki/x", true},
		{"jighub://a/b/issue/0", false},
		{"jighub://a/b/issue/tres", false},
		{"jighub://a/b/cambio/99999999999", false},
		{"jighub://a/b/archivo/", false},
		{"jighub://a/b/wiki/%2E%2E", false},
		{"jighub://a/%2E%2E/issue/1", false},
		{"jighub://a/b%2Fc/issue/1", false},
		{"jighub://a/b/otra/1", false},
		{"jighub://nada", false},
	} {
		asked = nil
		_, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: c.uri})
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) || rpc.Code != mcp.CodeResourceNotFound || rpc.Message != "Resource not found" {
			t.Errorf("%s: %v", c.uri, err)
		}
		if (len(asked) > 0) != c.called {
			t.Errorf("%s llamó a la API: %v", c.uri, asked)
		}
	}
	// Un «no» por permisos de algo que sí se ve dice qué falta, como en la herramienta.
	if _, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: "jighub://a/secreto/issue/1"}); err == nil || !strings.Contains(err.Error(), "project.read") {
		t.Errorf("sin permiso: %v", err)
	}
}
