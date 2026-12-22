package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/tokens"
)

// jigWrites son las operaciones del jigd de mentira que añaden código, lo cambian o ejecutan algo.
var jigWrites = []string{"project_create", "git_import", "import", "project_delete", "project_copy", "git_push", "approve", "reject", "run_approve",
	"verify_cancel", "cuts_resolve", "graft", "start", "land", "note", "mark_create", "mark_move", "mark_delete", "trunk_create", "trunk_close", "project_access"}

// written devuelve las escrituras que llegaron al jigd desde la posición `from`, y la posición de ahora.
func written(from int) ([]string, int) {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	var out []string
	for _, op := range lastJigd.ops[from:] {
		if slices.Contains(jigWrites, op) {
			out = append(out, op)
		}
	}
	return out, len(lastJigd.ops)
}

func TestSoloLaAdministracionLlegaAJig(t *testing.T) {
	t.Cleanup(func() { authz.RestrictCode(nil) })
	e := newEnv(t, func(c *config.Config) { c.ProjectCreation = "admin" })
	e.login(t) // ana
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	ana := mustUser(t, e, "ana")
	admin := func(id any, is bool) {
		t.Helper()
		if _, err := e.pl.Exec(ctx, `UPDATE users SET is_instance_admin = $2 WHERE id = $1`, id, is); err != nil {
			t.Fatal(err)
		}
	}
	admin(ana.ID, true)
	// bob es dueño de la organización: lo más que puede una cuenta que no administra la instalación.
	if _, err := e.pl.Exec(ctx, `WITH u AS (INSERT INTO users (handle, display_name) VALUES ('bob', 'Bob') RETURNING id)
		INSERT INTO org_members (org_id, user_id, role) SELECT $1, id, 'owner' FROM u`, org.ID); err != nil {
		t.Fatal(err)
	}
	bob := mustUser(t, e, "bob")

	// El token de bob se crea cuando todavía administraba: uno emitido antes tampoco sirve para escribir.
	admin(bob.ID, true)
	raw, _, err := tokens.New(e.pl, authz.New(e.q)).Create(ctx, accounts.Caller{Actor: authz.ActorOf(mustUser(t, e, "bob")), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: mustUser(t, e, "bob"), Name: "api", Permissions: []authz.Action{authz.ProjectRead, authz.OrgRead, authz.OrgProjectCreate, authz.ProjectPropose, authz.ProjectLand, authz.ProjectSettings, authz.ProjectApprove}})
	if err != nil {
		t.Fatal(err)
	}
	admin(bob.ID, false)

	ownerCookie := e.cookie
	e.cookie = e.loginAs(t, "bob")
	_, mark := written(0)

	for _, p := range []string{"/nuevo", "/importar", "/migrar/github", "/equipo/jig/derivar", "/equipo/jig/editar/README.md", "/equipo/jig/crear/", "/equipo/jig/eliminar/README.md", "/equipo/jig/mover/README.md", "/equipo/jig/nueva-carpeta/", "/bienvenida", "/proyectos", "/equipo/jig/contribuir"} {
		if w := e.get(t, p); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Crear proyectos se abrirá pronto.") {
			t.Errorf("GET %s: %d, sin la frase", p, w.Code)
		}
	}
	for _, p := range []string{"/proyectos", "/bienvenida"} {
		if b := e.get(t, p).Body.String(); strings.Contains(b, `href="/nuevo"`) || strings.Contains(b, `href="/importar"`) {
			t.Errorf("GET %s todavía enlaza a crear o importar", p)
		}
	}
	forms := map[string]url.Values{
		"/nuevo":                                 {"org": {"equipo"}, "nombre": {"trampa"}, "visibilidad": {"private"}},
		"/importar":                              {"org": {"equipo"}, "url": {"https://example.com/x.git"}},
		"/migrar/github":                         {"org": {"equipo"}},
		"/orgs/equipo/proyectos":                 {"nombre": {"trampa"}},
		"/equipo/jig/derivar":                    {"org": {"equipo"}, "nombre": {"copia"}},
		"/equipo/jig/editar":                     {"orig": {"README.md"}, "content": {"x"}},
		"/equipo/jig/eliminar":                   {"orig": {"README.md"}},
		"/equipo/jig/mover":                      {"ruta_orig": {"README.md"}},
		"/equipo/jig/vista-previa-readme":        {"content": {"x"}},
		"/equipo/jig/verificacion/probar":        {"tx": {"3"}},
		"/equipo/jig/verificacion/cancelar":      {},
		"/equipo/jig/aprobaciones/1/aprobar":     {},
		"/equipo/jig/aprobaciones/1/rechazar":    {"motivo": {"no"}},
		"/equipo/jig/marcadores":                 {"nombre": {"v1"}, "tx": {"1"}, "tipo": {"fixed"}},
		"/equipo/jig/marcadores/mover":           {"nombre": {"v1"}, "tx": {"2"}},
		"/equipo/jig/marcadores/borrar":          {"nombre": {"v1"}},
		"/equipo/jig/troncos":                    {"nombre": {"otro"}, "proposito": {"x"}},
		"/equipo/jig/troncos/cerrar":             {"nombre": {"otro"}},
		"/equipo/jig/ajustes/espejo":             {"url": {"https://example.com/x.git"}},
		"/equipo/jig/ajustes/borrar":             {"confirmacion": {"jig"}},
		"/equipo/jig/cambio/1/sugerencia/000001": {"accion": {"aplicar"}},
	}
	for p, f := range forms {
		w := e.cpost(t, p, f)
		// Los formularios de siempre niegan con una redirección y un aviso; lo que cuenta ahí es que jig no reciba nada (abajo).
		if w.Code < 400 && w.Code != http.StatusSeeOther {
			t.Errorf("POST %s: %d", p, w.Code)
		}
	}
	api := func(method, path, body string) int {
		r := httptest.NewRequest(method, origin+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+raw)
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w.Code
	}
	const base = "/api/v1/projects/equipo/jig"
	if c := api(http.MethodGet, base, ""); c != http.StatusOK {
		t.Fatalf("el token no lee: %d", c) // sin esto, los 403 de abajo no dirían nada
	}
	for _, c := range []struct{ method, path, body string }{
		{"POST", "/api/v1/orgs/equipo/projects", `{"slug":"trampa"}`},
		{"PATCH", base, `{"name":"x"}`},
		{"POST", base + "/proposals", `{"title":"t","files":[{"path":"a.txt","content":"x"}]}`},
		{"POST", base + "/markers", `{"name":"v2","tx":1,"reason":"x"}`},
		{"POST", base + "/trunks", `{"name":"otro","purpose":"x"}`},
		{"POST", base + "/releases", `{"tag":"v1","tx":1}`},
	} {
		if code := api(c.method, c.path, c.body); code != http.StatusForbidden {
			t.Errorf("%s %s: %d, se esperaba 403", c.method, c.path, code)
		}
	}
	var made int
	if err := e.pl.QueryRow(ctx, `SELECT count(*) FROM projects WHERE slug IN ('trampa', 'copia')`).Scan(&made); err != nil || made != 0 {
		t.Fatalf("quedaron %d proyectos creados (%v)", made, err)
	}
	got, mark := written(mark)
	if len(got) > 0 {
		t.Fatalf("una cuenta que no administra hizo llegar escrituras a jig: %v", got)
	}

	// La administración sí puede.
	e.cookie = ownerCookie
	// Este entorno no lleva el servicio de proyectos (503): lo que importa es que no le sale la frase.
	for _, p := range []string{"/nuevo", "/proyectos", "/equipo/jig/editar/README.md"} {
		if strings.Contains(e.get(t, p).Body.String(), "se abrirá pronto") {
			t.Errorf("GET %s: a la administración no se le cierra", p)
		}
	}
	for _, c := range []string{"/api/v1/orgs/equipo/projects"} {
		admin(bob.ID, true) // el mismo token, con su dueño en la administración: la negativa de antes era por la restricción
		if code := api(http.MethodPost, c, `{"slug":"registrado","jig_project":"jig"}`); code == http.StatusForbidden || code == http.StatusNotFound {
			t.Errorf("POST %s administrando: %d", c, code)
		}
		admin(bob.ID, false)
	}
	if w := e.cpost(t, "/equipo/jig/marcadores", url.Values{"nombre": {"v1"}, "tx": {"1"}, "tipo": {"fixed"}, "motivo": {"x"}}); w.Code >= 400 {
		t.Errorf("marcador de la administración: %d %.200s", w.Code, w.Body.String())
	}
	if got, _ := written(mark); !slices.Contains(got, "mark_create") {
		t.Errorf("la escritura de la administración no llegó a jig: %v", got)
	}
}

// Sin la restricción (`all`, lo de siempre) el dueño de una organización ve y usa lo de antes.
func TestCrearProyectosAbiertoATodos(t *testing.T) {
	e := newEnv(t, func(c *config.Config) { c.ProjectCreation = "all" })
	e.login(t)
	if strings.Contains(e.get(t, "/nuevo").Body.String(), "se abrirá pronto") {
		t.Errorf("con all no se cierra nada")
	}
	_, mark := written(0)
	e.cpost(t, "/equipo/jig/marcadores", url.Values{"nombre": {"v1"}, "tx": {"1"}, "tipo": {"fixed"}, "motivo": {"x"}})
	if got, _ := written(mark); !slices.Contains(got, "mark_create") {
		t.Errorf("con all, el marcador no llegó a jig: %v", got)
	}
}
