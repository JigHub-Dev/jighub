package web_test

// Quien administra la instalación no le presta el cargo a lo que aprueba: una aplicación, `jh` o `jig` llegan a lo que la persona
// ve por sus roles y a lo público. Solo lo lleva lo aprobado marcando «Administrar la instalación».

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/terminal"
	"jighub/internal/terminalid"
	"jighub/internal/tokens"
)

// adminEnv es la instalación de dos organizaciones con ana administrando; acme/secreto es privado y ajeno.
func adminEnv(t *testing.T) *devEnv {
	t.Helper()
	e := newDeviceEnv(t)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE handle = 'ana'`)
	if _, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: e.acme.ID, Slug: "abierto", Name: "abierto", JigdProject: "abierto", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	return e
}

func TestUnaAplicacionNoHeredaLaAdministracion(t *testing.T) {
	e := adminEnv(t)
	ctx := context.Background()
	for _, a := range []struct {
		client  string
		dynamic bool
	}{{"jhc_tercero", false}, {"jhc_mcp", true}} {
		p := store.CreateOAuthAppParams{ClientID: a.client, Name: a.client, RedirectUris: []string{oauthBack}, Scopes: []string{"project.read"}, Dynamic: a.dynamic}
		if !a.dynamic {
			owner := mustUser(t, e.env, "carla").ID
			p.OwnerUserID = &owner
		}
		if _, err := e.q.CreateOAuthApp(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	c := &canje{e: e.env, t: t}
	tok, _ := c.authorize("jhc_tercero", "project.read", nil)

	for path, want := range map[string]int{"/api/v1/projects/equipo/jig": 200, "/api/v1/projects/acme/abierto": 200, "/api/v1/projects/acme/secreto": 404} {
		if got, body := e.api(t, path, tok); got != want {
			t.Errorf("REST %s: %d %v", path, got, body)
		}
	}
	if got, body := e.api(t, "/api/v1/instance/registration", tok); got == 200 {
		t.Errorf("la aplicación lee la administración: %v", body)
	}

	if got, code := c.exchange(tok, "project:secreto:read"); code != "invalid_scope" {
		t.Errorf("canje del ajeno: %v %s", got, code)
	}
	// Pedir `all:read` da lo de cada proyecto que alcanza, nunca el alcance de todo el servidor.
	for _, scope := range []string{"", "all:read"} {
		got, code := c.exchange(tok, scope)
		if !slices.Contains(got, "project:jig:read") || slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "all:") || strings.Contains(s, ":secreto:") }) {
			t.Errorf("canje %q: %v %s", scope, got, code)
		}
	}

	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)
	sees := func(extra url.Values, project string) bool {
		t.Helper()
		extra.Set("resource", origin+"/mcp")
		raw, _ := c.authorize("jhc_mcp", "project.read", extra)
		return mcpSees(t, ts.URL, raw, project)
	}
	if !sees(url.Values{}, "equipo/jig") || sees(url.Values{}, "acme/secreto") {
		t.Error("MCP: sin la casilla solo se ve lo propio y lo público")
	}
	if !sees(url.Values{"extra": {"instance.manage"}}, "acme/secreto") {
		t.Error("MCP: con «Administrar la instalación» marcada se ve lo ajeno")
	}
}

func mcpSees(t *testing.T, base, raw, project string) bool {
	t.Helper()
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearer(raw)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "list_issues", Arguments: map[string]any{"project": project}})
	if err != nil {
		t.Fatal(err)
	}
	return !res.IsError
}

// El token personal sigue la misma regla, también el que ya estaba creado.
func TestUnTokenPersonalSoloAdministraSiSeMarco(t *testing.T) {
	e := adminEnv(t)
	ctx := context.Background()
	ana := mustUser(t, e.env, "ana")
	tk := tokens.New(e.pl, authz.New(e.q))
	mint := func(perms ...authz.Action) string {
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}, tokens.CreateInput{Owner: ana, Name: "personal", Permissions: perms, TTL: 24 * time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	plain := mint(authz.ProjectRead)
	ts := httptest.NewServer(e.h)
	t.Cleanup(ts.Close)

	for path, want := range map[string]int{"/api/v1/projects/equipo/jig": 200, "/api/v1/projects/acme/abierto": 200, "/api/v1/projects/acme/secreto": 404} {
		got, body := e.api(t, path, plain)
		if got != want {
			t.Errorf("REST %s: %d %v", path, got, body)
		}
		if want == 404 && !strings.Contains(fmt.Sprint(body), "Administrar la instalación") {
			t.Errorf("el «no» no dice qué falta: %v", body)
		}
	}
	if got, body := e.api(t, "/api/v1/instance/registration", plain); got != 403 || !strings.Contains(fmt.Sprint(body), "Administrar la instalación") {
		t.Errorf("administración sin la casilla: %d %v", got, body)
	}
	c := &canje{e: e.env, t: t}
	if got, code := c.exchange(plain, "project:secreto:read"); code != "invalid_scope" {
		t.Errorf("canje del ajeno: %v %s", got, code)
	}
	got, code := c.exchange(plain, "all:read")
	if !slices.Contains(got, "project:jig:read") || slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "all:") || strings.Contains(s, ":secreto:") }) {
		t.Errorf("canje all:read: %v %s", got, code)
	}
	if !mcpSees(t, ts.URL, plain, "equipo/jig") || mcpSees(t, ts.URL, plain, "acme/secreto") {
		t.Error("MCP: sin la casilla solo se ve lo propio y lo público")
	}
	expect(t, e.get(t, "/ajustes/tokens"), 200, "Todos tus proyectos", "no cuenta como acceso", `value="instance.manage"`)
	if regexp.MustCompile(`value="instance.manage"\s+checked`).MatchString(e.get(t, "/ajustes/tokens").Body.String()) {
		t.Error("la casilla no puede venir marcada")
	}

	marked := mint(authz.ProjectRead, authz.InstanceManage)
	if got, body := e.api(t, "/api/v1/projects/acme/secreto", marked); got != 200 {
		t.Errorf("con la casilla: %d %v", got, body)
	}
	if got, body := e.api(t, "/api/v1/instance/registration", marked); got != 200 {
		t.Errorf("administración con la casilla: %d %v", got, body)
	}
	if !mcpSees(t, ts.URL, marked, "acme/secreto") {
		t.Error("MCP: con la casilla se ve lo ajeno")
	}
	expect(t, e.get(t, "/ajustes/tokens"), 200, "Toda la instalación")
}

func TestJhSoloAdministraSiSeMarco(t *testing.T) {
	e := adminEnv(t)
	code := regexp.MustCompile(`[BCDFGHJKLMNPQRSTVWXZ]{4}-[BCDFGHJKLMNPQRSTVWXZ]{4}`)
	for _, marked := range []bool{false, true} {
		dir := filepath.Join(t.TempDir(), "cfg")
		run := func(args ...string) (int, string) {
			var out bytes.Buffer
			got := terminal.Ejecutar(context.Background(), terminal.Entorno{Args: args, Entrada: strings.NewReader(""), Salida: &out, Errores: io.Writer(&out),
				Var: func(k string) string {
					if k == strings.ToUpper(terminalid.Nombre)+"_CONFIG" {
						return dir
					}
					return ""
				},
				Maquina: "portátil de ana", Sistema: "darwin arm64", Transporte: aCasa{e.h},
				Dormir: func(context.Context, time.Duration) error {
					user := code.FindString(out.String())
					form := url.Values{"user_code": {user}, "permiso": {"project.comment"}, "alcance": {"todo"}}
					if marked {
						form.Add("permiso", "instance.manage")
					}
					expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, `value="instance.manage"`)
					expect(t, e.cpost(t, "/dispositivo/aprobar", form), 200, "Terminal conectada")
					return nil
				}})
			return got, out.String()
		}
		if got, out := run("entrar", origin); got != 0 {
			t.Fatalf("entrar: %d %s", got, out)
		}
		want := 5 // no encontrado
		if marked {
			want = 0
		}
		if got, out := run("issues", "acme/secreto"); got != want {
			t.Errorf("con la casilla=%v: salida %d, se esperaba %d: %s", marked, got, want, out)
		}
		if got, out := run("issues", "equipo/jig"); got != 0 {
			t.Errorf("con la casilla=%v, lo propio: %d %s", marked, got, out)
		}
	}
}

func TestJigLoginNoHeredaLaAdministracion(t *testing.T) {
	e := adminEnv(t)
	m := nuevaMaquina(t, "203.0.113.60")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "Conectar una máquina")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"todo"}}), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	if scope := jwtClaims(t, out)["scope"]; scope != "project:jig:land project:jig:read project:jig:verify_now" {
		t.Errorf("alcance: %v", scope)
	}
}
