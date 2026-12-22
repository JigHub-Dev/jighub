package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// De punta a punta con un jigd de verdad: dos definiciones con el mismo nombre (candidatas), el porqué de cada una sale de la
// autoría de sus líneas, y lo mismo por web, API y MCP. Un proyecto privado no dice nada a quien no lo lee.
func TestMoverseVaDeLaDefinicionAlPorque(t *testing.T) {
	jd := jigdtest.Start(t)
	uno := "package a\n\nfunc Saluda() string {\n\treturn \"hola\"\n}\n\nfunc Usa() { Saluda() }\n"
	jd.Create("demo", map[string]string{"a/uno.go": uno, "b/dos.go": "package b\n\nfunc Saluda() {}\n", "README.md": "# demo\n"})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	proj, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	visibility := func(v string) {
		t.Helper()
		if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: proj.ID, Visibility: v}); err != nil {
			t.Fatal(err)
		}
	}
	visibility("private")
	tk := tokens.New(pool, authz.New(q))
	token := func(handle string, member bool) string {
		t.Helper()
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if member {
			if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
				t.Fatal(err)
			}
		}
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"}, tokens.CreateInput{Owner: u, Name: "nav", Permissions: []authz.Action{authz.ProjectRead}})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	ana, eva := token("ana", true), token("eva", false)
	tx := jd.Land("demo", "", "Saluda con más ganas", map[string]string{"a/uno.go": strings.Replace(uno, "hola", "buenas", 1)})
	if _, _, err := index.Refresh(ctx, q, jigd.New(jd.Socket), proj); err != nil {
		t.Fatal(err)
	}

	get := func(path, tok string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
		if tok != "" {
			r.Header.Set("Authorization", "Bearer "+tok)
		}
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, r)
		return w
	}
	api := "/api/v1/projects/equipo/demo/symbols"
	rutas := []string{api + "?q=Salu", api + "/definition?name=Saluda", api + "/outline?path=a/uno.go"}
	// quien no puede leer el proyecto no recibe definiciones, usos, motivos ni recuentos
	for _, tok := range []string{"", eva} {
		for _, ruta := range rutas {
			if w := get(ruta, tok); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Saluda") {
				t.Errorf("privado %s: %d %s", ruta, w.Code, w.Body.String())
			}
		}
	}
	for _, ruta := range []string{"/equipo/demo/simbolos?q=Saluda", "/equipo/demo/simbolos/definiciones?nombre=Saluda", "/equipo/demo/simbolos/referencias?nombre=Saluda",
		"/equipo/demo/simbolos/nombres?ruta=a/uno.go"} {
		if w := get(ruta, ""); w.Code == http.StatusOK || strings.Contains(w.Body.String(), "a/uno.go:3") {
			t.Errorf("privado %s: %d", ruta, w.Code)
		}
	}

	var def struct {
		Candidates []struct {
			Path       string `json:"path"`
			Line       int    `json:"line"`
			LastChange *struct {
				Tx        uint64 `json:"tx"`
				Motive    string `json:"motive"`
				WholeFile bool   `json:"whole_file"`
			} `json:"last_change"`
		} `json:"candidates"`
		References struct {
			Files []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"references"`
		Index struct {
			Pending int `json:"pending"`
		} `json:"index"`
	}
	w := get(api+"/definition?name=Saluda&path=b/dos.go", ana)
	if w.Code != 200 {
		t.Fatalf("definición: %d %s", w.Code, w.Body.String())
	}
	if err := json.Unmarshal(w.Body.Bytes(), &def); err != nil {
		t.Fatal(err)
	}
	c := def.Candidates
	if len(c) != 2 || c[0].Path != "b/dos.go" || c[1].Path != "a/uno.go" || c[1].Line != 3 {
		t.Fatalf("candidatas: %s", w.Body.String())
	}
	if c[1].LastChange == nil || c[1].LastChange.Tx != tx || c[1].LastChange.Motive != "Saluda con más ganas" || c[1].LastChange.WholeFile {
		t.Errorf("porqué de a/uno.go: %s", w.Body.String())
	}
	if c[0].LastChange == nil || c[0].LastChange.Tx >= tx {
		t.Errorf("porqué de b/dos.go: %s", w.Body.String())
	}
	if len(def.References.Files) == 0 || def.Index.Pending != 0 {
		t.Errorf("usos o índice: %s", w.Body.String())
	}
	w = get(api+"/outline?path=a/uno.go", ana)
	mustContain(t, "esquema", w.Body.String(), `"name":"Saluda"`, `"name":"Usa"`)

	// sin cuenta, con el proyecto público
	visibility("public")
	for _, ruta := range rutas {
		if w := get(ruta, ""); w.Code != 200 || !strings.Contains(w.Body.String(), "Saluda") {
			t.Errorf("público %s: %d %s", ruta, w.Code, w.Body.String())
		}
	}
	b := body(get("/equipo/demo/simbolos/definiciones?nombre=Saluda&en=@"+strconv.FormatUint(tx, 10), ""))
	mustContain(t, "panel", b, "Candidatas", "Saluda con más ganas", `href="/equipo/demo/cambio/`+strconv.FormatUint(tx, 10)+`"`)
	b = body(get("/equipo/demo/simbolos/nombres?ruta=a/uno.go&en=@"+strconv.FormatUint(tx, 10), ""))
	mustContain(t, "nombres", b, `"Saluda"`, `"Usa"`, `"lang":"go"`)

	// MCP
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(ana)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	call := func(name string, args map[string]any, wants ...string) {
		t.Helper()
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var out strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				out.WriteString(tc.Text)
			}
		}
		if res.IsError {
			t.Fatalf("%s: %s", name, out.String())
		}
		mustContain(t, name, out.String(), wants...)
	}
	call("find_symbol", map[string]any{"project": "equipo/demo", "name": "Saluda"}, "2 candidatas", "Saluda con más ganas", "a/uno.go:3", "Usos:", "===== INICIO DEL TEXTO AJENO")
	call("find_symbol", map[string]any{"project": "equipo/demo", "name": "salu"}, "Lo contienen", "a/uno.go:3")
	call("file_outline", map[string]any{"project": "equipo/demo", "path": "a/uno.go"}, "2 símbolos", "func Saluda", "func Usa")
}
