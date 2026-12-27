package web_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/accounts"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/enclaro"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Antes de que más gente vea un proyecto se mira toda su historia y todos sus troncos: por la web, la API y MCP para y dice
// dónde, sin la clave, y se sigue confirmando las rutas.
func TestClavesAntesDeAbrir(t *testing.T) {
	jd := jigdtest.Start(t)
	// Con menos de cinco caracteres distintos tras el prefijo serían inventadas (internal/secretos) y no frenarían.
	key, token, hidden := claveDeMentira(), "ghp_"+strings.Repeat("Zq7Rm2", 6), "ghp_"+strings.Repeat("Kw3Mp9", 6)
	// Lo que el jig.toml reserva en `[export] private` se mira igual: un proyecto es público entero.
	jd.Create("demo", map[string]string{"README.md": "# demo\n", "jig.toml": "[export]\nprivate = [\"interno/**\"]\n",
		"interno/c.go": "package a\n\nconst h = \"" + hidden + "\"\n"})
	jd.Land("demo", "", "clave", map[string]string{"conf.go": "package a\n\nconst k = \"" + key + "\"\n"})
	jd.Delete("demo", "quita la clave", "conf.go")
	jd.Call("trunk_create", map[string]any{"project": "demo", "name": "v1", "purpose": "prueba"})
	jd.Land("demo", "v1", "otra en v1", map[string]string{"v1.go": "package a\n\nconst t = \"" + token + "\"\n"})

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	ana, err := q.GetUserByHandleLower(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	raw, _, err := tokens.New(pool, authz.New(q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: ana, Name: "abrir", Permissions: []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectVisibility}})
	if err != nil {
		t.Fatal(err)
	}
	visibility := func() (v string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT visibility FROM projects WHERE slug = 'demo'`).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	noValues := func(where, s string) {
		t.Helper()
		if strings.Contains(s, key) || strings.Contains(s, token) || strings.Contains(s, hidden) {
			t.Errorf("%s: enseña la clave", where)
		}
	}
	found := []string{"conf.go, línea 3 (@2)", "v1.go, línea 3 (v1@2)", "interno/c.go, línea 3 (@1)"}

	// Web.
	const settings = "/equipo/demo/ajustes/visibilidad"
	expect(t, e.get(t, "/equipo/demo/ajustes/acceso"), 200, enclaro.AlHacerPublico)
	page := expect(t, e.post(t, settings, url.Values{"visibilidad": {"public"}}, nil), 422, append(slices.Clone(found), `name="confirmo"`, enclaro.AlHacerPublico)...)
	noValues("web", page)
	// Sin marcar la casilla, o confirmando solo una ruta, no se abre.
	expect(t, e.post(t, settings, url.Values{"visibilidad": {"public"}, "secreto": {"conf.go", "interno/c.go", "v1.go"}}, nil), 422)
	expect(t, e.post(t, settings, url.Values{"visibilidad": {"public"}, "confirmo": {"1"}, "secreto": {"conf.go"}}, nil), 422)

	// API.
	api := func(body string) (int, string) {
		r := httptest.NewRequest(http.MethodPut, "http://localhost:8080/api/v1/projects/equipo/demo/visibility", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+raw)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		out, _ := io.ReadAll(w.Result().Body)
		return w.Code, string(out)
	}
	code, out := api(`{"visibility":"public"}`)
	if code != 422 || !strings.Contains(out, `"possible_secret"`) || !strings.Contains(out, `"allow_secrets":["conf.go","interno/c.go","v1.go"]`) || !strings.Contains(out, "v1@2") {
		t.Fatalf("API: %d %s", code, out)
	}
	noValues("API", out)
	if !strings.Contains(out, enclaro.AlHacerPublico) {
		t.Errorf("API: falta el aviso de hacer público: %s", out)
	}

	// El espejo a git solo envía `principal`: lo de otro tronco no frena.
	var id uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT id FROM projects WHERE slug = 'demo'`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	demo, err := q.GetProjectByID(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	var stop *claves.Stop
	if _, err := srv.Secrets().ReviewMirror(ctx, demo, nil); !errors.As(err, &stop) || !slices.Equal(stop.Paths(), []string{"conf.go", "interno/c.go"}) {
		t.Errorf("espejo: %v", err)
	}

	// MCP.
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	session, err := mcp.NewClient(&mcp.Implementation{Name: "prueba", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: ts.URL + "/mcp", HTTPClient: &http.Client{Transport: bearer(raw)}, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	call := func(args map[string]any) (string, bool) {
		t.Helper()
		res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "set_project_visibility", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		return b.String(), res.IsError
	}
	text, bad := call(map[string]any{"project": "equipo/demo", "visibility": "internal"})
	if !bad || !strings.Contains(text, "allow_secrets") || !strings.Contains(text, found[1]) {
		t.Fatalf("MCP: %v %s", bad, text)
	}
	noValues("MCP", text)
	if visibility() != authz.VisPrivate {
		t.Fatal("se abrió sin confirmar")
	}

	// Confirmando se abre, por cada vía, y queda quién y qué en la auditoría.
	if text, bad = call(map[string]any{"project": "equipo/demo", "visibility": "internal", "allow_secrets": []string{"conf.go", "interno/c.go", "v1.go"}}); bad || visibility() != authz.VisInternal {
		t.Fatalf("MCP confirmado: %v %s", bad, text)
	}
	if code, out = api(`{"visibility":"public","allow_secrets":["conf.go","interno/c.go","v1.go"]}`); code != 200 || visibility() != authz.VisPublic {
		t.Fatalf("API confirmado: %d %s", code, out)
	}
	if code, out = api(`{"visibility":"private"}`); code != 200 { // cerrar no mira nada
		t.Fatalf("cerrar: %d %s", code, out)
	}
	expect(t, e.post(t, settings, url.Values{"visibilidad": {"public"}, "confirmo": {"1"}, "secreto": {"conf.go", "interno/c.go", "v1.go"}}, nil), 303)
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'project.visibility' AND actor_id = $1 AND detail ? 'claves_confirmadas'`, ana.ID); n != 3 {
		t.Errorf("confirmaciones en la auditoría: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE detail::text LIKE '%' || $1 || '%' OR detail::text LIKE '%' || $2 || '%'`, key, token); n != 0 {
		t.Errorf("la auditoría guarda la clave: %d", n)
	}

	// La página de claves nombra el tronco y no enlaza su @N como si fuera de principal.
	list := body(e.get(t, "/equipo/demo/claves"))
	if !strings.Contains(list, "v1.go, línea 3 (v1@2)") || strings.Contains(list, "/archivo/@2/v1.go") {
		t.Errorf("página de claves: falta el tronco")
	}

	// Traspasar a donde lo ve alguien más avisa igual: llega privado, así que de la organización destino solo lo leen sus dueñas.
	if code, out = api(`{"visibility":"private"}`); code != 200 {
		t.Fatalf("cerrar: %d %s", code, out)
	}
	other, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	luis, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "luis", DisplayName: "Luis"})
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []store.AddOrgMemberParams{{OrgID: other.ID, UserID: ana.ID, Role: "owner"}, {OrgID: other.ID, UserID: luis.ID, Role: "owner"}} {
		if err := q.AddOrgMember(ctx, m); err != nil {
			t.Fatal(err)
		}
	}
	const move = "/equipo/demo/ajustes/traspasar"
	noValues("traspaso", expect(t, e.post(t, move, url.Values{"destino": {"otra"}, "confirmar": {"demo"}}, nil), 422, found...))
	expect(t, e.post(t, move, url.Values{"destino": {"otra"}, "confirmar": {"demo"}, "confirmo": {"1"}, "secreto": {"conf.go", "interno/c.go", "v1.go"}}, nil), 303)
	if n := e.cuenta(t, `SELECT count(*) FROM projects WHERE slug = 'demo' AND org_id = $1`, other.ID); n != 1 {
		t.Error("no se traspasó tras confirmar")
	}
}
