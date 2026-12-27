package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type fixture struct {
	t    *testing.T
	spec contrato // lo que get y send cotejan (contrato_respuestas_test.go)
	h    http.Handler
	a    *api.API
	pool *pgxpool.Pool
	q    *store.Queries
	tok  *tokens.Service
	acc  *accounts.Service
	org  store.Organization
	pub  store.Project
	priv store.Project
	ana  store.User // contribuidora de la org y del privado
	beto store.User // contribuidor de la org, sin acceso al privado
	bot  store.User // agente de Ana
}

func setup(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	az := authz.New(q)
	f := &fixture{t: t, q: q, tok: tokens.New(pool, az), acc: accounts.New(pool, az)}
	f.a = api.New(api.Deps{Q: q, Authz: az, Tokens: f.tok, BaseURL: "https://hub.example.com", DB: pool, SecretKey: testSecretKey})
	f.h, f.pool = f.a, pool
	mk := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: strings.ToUpper(h)})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	f.ana, f.beto = mk("ana"), mk("beto")
	var err error
	if f.org, err = q.CreateOrg(ctx, store.CreateOrgParams{Slug: "acme", Name: "Acme"}); err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{f.ana, f.beto} {
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	if f.pub, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "abierto", Name: "Abierto", JigdProject: "abierto", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	if f.priv, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.org.ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if f.bot, err = f.acc.CreateAgent(ctx, f.caller(f.ana), accounts.AgentInput{Handle: "claude-ana"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) caller(u store.User) accounts.Caller {
	return accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"}
}

func (f *fixture) token(t *testing.T, owner, by store.User, perms ...authz.Action) string {
	t.Helper()
	raw, _, err := f.tok.Create(context.Background(), f.caller(by), tokens.CreateInput{Owner: owner, Name: "t", Permissions: perms})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f *fixture) get(path, token string) (int, map[string]any, []any, http.Header) {
	req := httptest.NewRequest("GET", path, nil)
	req.RemoteAddr = "198.51.100.3:5555"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	f.serve(w, req)
	var obj map[string]any
	var arr []any
	_ = json.Unmarshal(w.Body.Bytes(), &obj)
	if _, paged := obj["next_cursor"]; paged { // las listas vienen como {data, next_cursor}
		arr, _ = obj["data"].([]any)
	}
	return w.Code, obj, arr, w.Header()
}

func slugs(arr []any, key string) []string {
	var out []string
	for _, v := range arr {
		out = append(out, v.(map[string]any)[key].(string))
	}
	return out
}

func errCode(obj map[string]any) string {
	if e, ok := obj["error"].(map[string]any); ok {
		return e["code"].(string)
	}
	return ""
}

func TestAnonimoSoloVeLoPublico(t *testing.T) {
	f := setup(t)
	code, _, arr, _ := f.get("/api/v1/projects", "")
	if code != 200 || len(arr) != 1 || slugs(arr, "slug")[0] != "abierto" {
		t.Fatalf("un anónimo ve solo el proyecto público: %d %v", code, arr)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/abierto", ""); code != 200 {
		t.Fatalf("proyecto público sin token: %d", code)
	}
	if code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado", ""); code != 404 || errCode(obj) != "not_found" {
		t.Fatalf("el privado no se revela: %d %v", code, obj)
	}
	for _, p := range []string{"/api/v1/user", "/api/v1/orgs", "/api/v1/orgs/acme", "/api/v1/orgs/acme/members"} {
		if code, _, _, h := f.get(p, ""); code != 401 || !strings.HasPrefix(h.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s sin token debe ser 401: %d", p, code)
		}
	}
}

func TestUsuarioYOrganizaciones(t *testing.T) {
	f := setup(t)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.OrgRead, authz.UserRead)
	code, obj, _, h := f.get("/api/v1/user", tok)
	if code != 200 || obj["handle"] != "ana" || obj["kind"] != "person" || h.Get("Cache-Control") != "private, no-cache" || h.Get("ETag") == "" {
		t.Fatalf("/user: %d %v", code, obj)
	}
	tj := obj["token"].(map[string]any)
	if tj["name"] != "t" || len(tj["permissions"].([]any)) != 3 || tj["expires_at"] == "" {
		t.Fatalf("el token se describe a sí mismo: %v", tj)
	}
	if orgs := obj["orgs"].([]any); len(orgs) != 1 || orgs[0].(map[string]any)["role"] != "contributor" {
		t.Fatalf("orgs en /user: %v", obj["orgs"])
	}
	if _, _, arr, _ := f.get("/api/v1/orgs", tok); len(arr) != 1 || slugs(arr, "slug")[0] != "acme" {
		t.Fatalf("/orgs: %v", arr)
	}
	code, _, arr, _ := f.get("/api/v1/orgs/acme/members", tok)
	if code != 200 || len(arr) != 2 { // ana y beto; el agente de una persona no es miembro de la org
		t.Fatalf("miembros: %d %v", code, arr)
	}
	// Sin el permiso org.read en el token no ve la organización, aunque Ana sí pueda.
	narrow := f.token(t, f.ana, f.ana, authz.ProjectRead)
	if code, obj, _, _ := f.get("/api/v1/orgs/acme/members", narrow); code != 404 {
		t.Fatalf("un token sin org.read no ve la organización: %d %v", code, obj)
	}
	if _, _, arr, _ := f.get("/api/v1/orgs", narrow); len(arr) != 0 {
		t.Fatalf("/orgs con token sin org.read: %v", arr)
	}
	// El token sin user.read no lee /user.
	if code, obj, _, _ := f.get("/api/v1/user", narrow); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("/user sin user.read: %d %v", code, obj)
	}
	// Quien no es de la org recibe 404, no 403.
	outsider, _ := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	ot := f.token(t, outsider, outsider, authz.OrgRead, authz.ProjectRead)
	if code, _, _, _ := f.get("/api/v1/orgs/acme", ot); code != 404 {
		t.Fatalf("un externo no ve la org: %d", code)
	}
	if code, _, arr, _ := f.get("/api/v1/orgs/acme/projects", ot); code != 200 || len(arr) != 1 {
		t.Fatalf("un externo ve los proyectos públicos de la org: %d %v", code, arr)
	}
}

func TestProyectosConElMismoCan(t *testing.T) {
	f := setup(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectLand)

	_, _, arr, _ := f.get("/api/v1/projects", ana)
	if got := slugs(arr, "slug"); len(got) != 2 || got[0] != "abierto" || got[1] != "cerrado" {
		t.Fatalf("Ana ve los dos: %v", got)
	}
	_, _, arr, _ = f.get("/api/v1/projects", beto)
	if got := slugs(arr, "slug"); len(got) != 1 || got[0] != "abierto" {
		t.Fatalf("Beto solo ve el público: %v", got)
	}
	code, obj, _, _ := f.get("/api/v1/projects/acme/cerrado", ana)
	if code != 200 || obj["role"] != "maintainer" || obj["visibility"] != "private" || obj["url"] != "https://hub.example.com/acme/cerrado" || obj["jig_project"] != "cerrado" {
		t.Fatalf("detalle: %d %v", code, obj)
	}
	can := map[string]bool{}
	for _, c := range obj["can"].([]any) {
		can[c.(string)] = true
	}
	if !can["project.read"] || !can["project.land"] || can["project.approve"] || can["project.comment"] {
		t.Fatalf("`can` refleja usuario ∩ token: %v", can)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado", beto); code != 404 {
		t.Fatalf("Beto no ve el privado: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/no-existe", ana); code != 404 {
		t.Fatalf("inexistente: %d", code)
	}
	if code, _, _, _ := f.get("/api/v1/projects/nadie/cerrado", ana); code != 404 {
		t.Fatalf("org inexistente: %d", code)
	}
	// Un agente de Ana solo ve lo que se le concedió, no lo de su responsable.
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead)
	_, _, arr, _ = f.get("/api/v1/projects", bot)
	if got := slugs(arr, "slug"); len(got) != 1 || got[0] != "abierto" {
		t.Fatalf("el agente no hereda el acceso privado de Ana: %v", got)
	}
	if err := f.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	_, _, arr, _ = f.get("/api/v1/projects", bot)
	if got := slugs(arr, "slug"); len(got) != 2 {
		t.Fatalf("con acceso concedido, lo ve: %v", got)
	}
	code, obj, _, _ = f.get("/api/v1/user", f.token(t, f.bot, f.ana, authz.UserRead))
	if code != 200 || obj["kind"] != "agent" || obj["responsible"].(map[string]any)["handle"] != "ana" {
		t.Fatalf("el agente dice quién es su responsable: %d %v", code, obj)
	}
}

func TestCredencialesMalas(t *testing.T) {
	f := setup(t)
	good := f.token(t, f.ana, f.ana, authz.ProjectRead)
	cases := []struct {
		name   string
		header string
		url    string
		code   int
		err    string
	}{
		{"token inventado", "Bearer jh_pat_" + strings.Repeat("x", 40), "/api/v1/projects", 401, "invalid_token"},
		{"esquema Basic", "Basic YTpi", "/api/v1/projects", 401, "unauthorized"},
		{"sin esquema", good, "/api/v1/projects", 401, "unauthorized"},
		{"token en la URL", "", "/api/v1/projects?access_token=" + good, 400, "invalid_request"},
		{"ruta inexistente", "Bearer " + good, "/api/v1/nada", 404, "not_found"},
	}
	for _, c := range cases {
		req := httptest.NewRequest("GET", c.url, nil)
		if c.header != "" {
			req.Header.Set("Authorization", c.header)
		}
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		var obj map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &obj)
		if w.Code != c.code || errCode(obj) != c.err {
			t.Errorf("%s: %d %v, se esperaba %d %s", c.name, w.Code, obj, c.code, c.err)
		}
	}
	// Un token revocado deja de valer y la API lo anota en la auditoría.
	list, _ := f.tok.List(context.Background(), f.caller(f.ana), f.ana)
	if err := f.tok.Revoke(context.Background(), f.caller(f.ana), list[0].ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _, _ := f.get("/api/v1/projects", good); code != 401 {
		t.Fatalf("revocado: %d", code)
	}
	// Métodos que no son de lectura no existen en esta versión.
	req := httptest.NewRequest("POST", "/api/v1/projects", nil)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != 405 && w.Code != 404 {
		t.Fatalf("POST no está permitido: %d", w.Code)
	}
}

func TestPaginacionYLimite(t *testing.T) {
	f := setup(t)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)
	for _, slug := range []string{"p1", "p2", "p3"} {
		if _, err := f.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: f.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "public"}); err != nil {
			t.Fatal(err)
		}
	}
	// Cursor: dos por página, sin repetir ni saltar, hasta agotar los cinco.
	var seen []string
	url := "/api/v1/projects?limit=2"
	for pages := 0; pages < 10; pages++ {
		code, obj, arr, h := f.get(url, tok)
		if code != 200 {
			t.Fatalf("página %d: %d %v", pages, code, obj)
		}
		seen = append(seen, slugs(arr, "slug")...)
		next, _ := obj["next_cursor"].(string)
		if next == "" {
			if h.Get("Link") != "" {
				t.Fatal("la última página no lleva Link")
			}
			break
		}
		if !strings.Contains(h.Get("Link"), "cursor="+next) || !strings.HasSuffix(h.Get("Link"), `rel="next"`) {
			t.Fatalf("Link: %q", h.Get("Link"))
		}
		url = "/api/v1/projects?limit=2&cursor=" + next
	}
	if len(seen) != 5 || seen[0] != "abierto" || seen[4] != "p3" {
		t.Fatalf("recorrido por cursor: %v", seen)
	}
	if code, obj, _, _ := f.get("/api/v1/projects?cursor=!!", tok); code != 400 || errCode(obj) != "invalid_cursor" {
		t.Fatalf("cursor roto: %d %v", code, obj)
	}
	if code, obj, _, _ := f.get("/api/v1/projects?limit=500", tok); code != 400 || errCode(obj) != "invalid_request" {
		t.Fatalf("limit fuera de rango: %d %v", code, obj)
	}
	// Todo error trae request_id, y el mismo valor va en la cabecera.
	_, obj, _, h := f.get("/api/v1/projects/acme/nada", "")
	if e := obj["error"].(map[string]any); e["request_id"] == "" || e["request_id"] != h.Get("X-Request-Id") {
		t.Fatalf("request_id: %v %v", e, h)
	}
	// ETag y 304: la misma lista pedida con If-None-Match no se vuelve a enviar.
	req := httptest.NewRequest("GET", "/api/v1/projects/acme/abierto", nil)
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	et := w.Header().Get("ETag")
	req = httptest.NewRequest("GET", "/api/v1/projects/acme/abierto", nil)
	req.Header.Set("If-None-Match", et)
	w = httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if et == "" || w.Code != 304 || w.Body.Len() != 0 {
		t.Fatalf("ETag/304: %q %d %q", et, w.Code, w.Body.String())
	}
	// Un método que no existe contesta con el mismo formato de error.
	req = httptest.NewRequest("DELETE", "/api/v1/projects", nil)
	w = httptest.NewRecorder()
	f.h.ServeHTTP(w, req)
	if w.Code != 405 || !strings.Contains(w.Body.String(), "method_not_allowed") {
		t.Fatalf("405: %d %s", w.Code, w.Body.String())
	}
	// Límite por token (y por IP para anónimos), con sus cabeceras.
	lim := api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://x", AnonPerMinute: 2})
	for i, want := range []int{200, 200, 429} {
		req := httptest.NewRequest("GET", "/api/v1/projects", nil)
		req.RemoteAddr = "192.0.2.9:1"
		w := httptest.NewRecorder()
		lim.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("petición %d: %d, se esperaba %d", i, w.Code, want)
		}
		if w.Header().Get("X-RateLimit-Limit") != "2" || w.Header().Get("X-RateLimit-Reset") == "" {
			t.Fatalf("cabeceras de límite: %v", w.Header())
		}
		if want == 429 && w.Header().Get("Retry-After") == "" {
			t.Fatal("falta Retry-After")
		}
	}
}
