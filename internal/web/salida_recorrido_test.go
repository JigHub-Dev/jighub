package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/store"
)

// marca solo se escribe en cuerpos: así no viaja en ninguna dirección y, si sale en una respuesta, salió del proyecto.
const marca = "zzmarca"

var enlaceDePagina = regexp.MustCompile(`(?:href|src|hx-get)="(/[^"#]*)`)

// pide hace una petición a la aplicación; sin token, con la sesión puesta.
func pide(t *testing.T, e *env, method, path, token, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	} else {
		r.AddCookie(e.cookie)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	if w.Code == http.StatusTooManyRequests {
		t.Fatalf("%s %s: frenada; la comprobación no vale", method, path)
	}
	return w.Code, w.Body.String() + "\n" + w.Header().Get("Location")
}

// paginas recorre la web siguiendo enlaces desde seeds, hasta max, y devuelve cuáles enseñan la marca.
func paginas(t *testing.T, e *env, seeds []string, max int) (marked []string) {
	seen := map[string]bool{}
	for queue := slices.Clone(seeds); len(queue) > 0 && len(seen) < max; queue = queue[1:] {
		p := queue[0]
		if seen[p] {
			continue
		}
		seen[p] = true
		_, b := pide(t, e, "GET", p, "", "")
		if strings.Contains(b, marca) {
			marked = append(marked, p)
		}
		for _, m := range enlaceDePagina.FindAllStringSubmatch(b, -1) {
			l := strings.ReplaceAll(m[1], "&amp;", "&")
			if strings.HasPrefix(l, "//") || strings.HasPrefix(l, "/static") || strings.HasPrefix(l, "/salir") || strings.HasPrefix(l, "/ayuda") ||
				strings.HasPrefix(l, "/api/") || strings.Contains(l, "idioma=") || strings.HasSuffix(l, "/eventos") || strings.Contains(l, "/vivo") {
				continue
			}
			queue = append(queue, l)
		}
	}
	return marked
}

var parametroDeRuta = regexp.MustCompile(`\{[^}]+\}`)

// rutasDeLectura son los GET de la API, rellenados con este proyecto, y las búsquedas.
func rutasDeLectura(e *env) []string {
	values := map[string]string{"{org}": "equipo", "{project}": "jig", "{number}": "1", "{tx}": "1", "{handle}": "paco", "{slug}": "guia", "{team}": "nucleo"}
	out := []string{"/api/v1/search?q=reservado", "/api/v1/search/issues?q=reservado", "/api/v1/user/notifications?all=true", "/api/v1/user/events"}
	for _, route := range e.srv.APIRoutesForTest() {
		if method, path, ok := strings.Cut(route, " "); ok && method == "GET" {
			out = append(out, parametroDeRuta.ReplaceAllStringFunc(path, func(k string) string {
				if v, ok := values[k]; ok {
					return v
				}
				return "1"
			}))
		}
	}
	return out
}

func apiConMarca(t *testing.T, e *env, token string) (marked []string) {
	for _, p := range rutasDeLectura(e) {
		if _, b := pide(t, e, "GET", p, token, ""); strings.Contains(b, marca) {
			marked = append(marked, p)
		}
	}
	return marked
}

// mcpConMarca llama a toda herramienta de solo lectura y devuelve las que contestan con la marca.
func mcpConMarca(t *testing.T, e *env, token string) (marked []string) {
	ts := httptest.NewServer(e.h)
	defer ts.Close()
	ctx := context.Background()
	s, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(token)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	tools, err := s.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]any{"org": "equipo", "project": "equipo/jig", "number": 1, "tx": 1, "q": "reservado", "query": "reservado", "handle": "paco", "slug": "guia", "page": "guia"}
	for _, tool := range tools.Tools {
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			continue
		}
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Properties map[string]struct {
				Type any
				Enum []any
			}
			Required []string
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		args := map[string]any{}
		for name, p := range schema.Properties {
			v, known := values[name]
			switch {
			case known:
			case !slices.Contains(schema.Required, name):
				continue
			case len(p.Enum) > 0:
				v = p.Enum[0]
			case p.Type == "integer" || p.Type == "number":
				v = 1
			case p.Type == "boolean":
				v = false
			case p.Type == "array":
				v = []any{}
			default:
				v = "1"
			}
			args[name] = v
		}
		res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: args})
		if err != nil || res.IsError {
			continue
		}
		if out, _ := json.Marshal(res); strings.Contains(string(out), marca) {
			marked = append(marked, tool.Name)
		}
	}
	return marked
}

// Recorre la web, la API y el MCP de una persona antes y después de que la saquen de la organización: lo que antes veía de un
// proyecto privado no le sale después por ninguna pantalla, ruta ni herramienta, tampoco las que se añadan más adelante.
func TestSalidaDeLaOrganizacionRecorrido(t *testing.T) {
	e := newEnv(t)
	// Cientos de peticiones seguidas: con el ritmo de fábrica se frenarían a medias.
	e.sql(t, `INSERT INTO instance_settings (key, value) VALUES ('ritmo:web', '100000'), ('ritmo:token', '100000'), ('ritmo:account', '100000')`)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	paco, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "paco", DisplayName: "Paco"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: paco.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.lectorDeJig(t, paco.ID)

	owner := e.newToken(t, "siembra", "project.read", "project.comment", "project.land")
	const p = "/api/v1/projects/equipo/jig"
	for _, s := range [][2]string{
		{p + "/issues", `{"title":"Uno","body":"` + marca + ` reservado @paco","assignees":["paco"]}`},
		{p + "/issues/1/comments", `{"body":"` + marca + ` reservado"}`},
		{p + "/discussions", `{"title":"Guía","body":"` + marca + ` reservado","category":"general"}`},
		{p + "/wiki/pages", `{"title":"guia","body":"` + marca + ` reservado"}`},
	} {
		if code, b := pide(t, e, "POST", s[0], owner, s[1]); code >= 300 {
			t.Fatalf("siembra %s: %d %.300s", s[0], code, b)
		}
	}
	ownerCookie := e.cookie

	session := e.loginAs(t, "paco")
	e.cookie = session
	token := e.newToken(t, "de-paco", "project.read", "user.read")
	seeds := []string{"/", "/avisos", "/issues", "/equipo", "/equipo/jig", "/equipo/jig/issues", "/equipo/jig/issues/1",
		"/equipo/jig/discusiones", "/equipo/jig/discusiones/1", "/equipo/jig/wiki", "/equipo/jig/wiki/guia", "/buscar?q=reservado", "/ajustes/datos/descargar"}
	web, api, tools := paginas(t, e, seeds, 120), apiConMarca(t, e, token), mcpConMarca(t, e, token)
	// Sin esto, lo de después no diría nada.
	if len(web) < 5 || len(api) < 4 || len(tools) < 3 {
		t.Fatalf("antes de salir tenía que verlo: web %v, api %v, mcp %v", web, api, tools)
	}

	e.cookie = ownerCookie
	if w := e.cpost(t, "/orgs/equipo/miembros/"+paco.ID.String()+"/quitar", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("quitar: %d", w.Code)
	}

	e.cookie = session
	if left := paginas(t, e, append(web, seeds...), 120); len(left) > 0 {
		t.Errorf("la web aún lo enseña: %v", left)
	}
	if left := apiConMarca(t, e, token); len(left) > 0 {
		t.Errorf("la API aún lo enseña: %v", left)
	}
	if left := mcpConMarca(t, e, token); len(left) > 0 {
		t.Errorf("el MCP aún lo enseña: %v", left)
	}
}
