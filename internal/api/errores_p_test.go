package api_test

// Cuando algo no se puede leer, la API no contesta «no existe», una lista vacía ni «guardado»: lo dice. El fallo se provoca
// quitando de su sitio la tabla que hace falta.

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/proposals"
)

func (f *fixture) sql(t *testing.T, q string) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), q); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

// sinTabla quita la tabla y devuelve cómo ponerla de vuelta.
func (f *fixture) sinTabla(t *testing.T, table string) func() {
	t.Helper()
	f.sql(t, "ALTER TABLE "+table+" RENAME TO "+table+"_fuera")
	return func() { f.sql(t, "ALTER TABLE "+table+"_fuera RENAME TO "+table) }
}

// sinColumna rompe solo las consultas que leen esa columna: lo demás de la página sigue respondiendo.
func (f *fixture) sinColumna(t *testing.T, table, column string) func() {
	t.Helper()
	f.sql(t, "ALTER TABLE "+table+" RENAME COLUMN "+column+" TO "+column+"_fuera")
	return func() { f.sql(t, "ALTER TABLE "+table+" RENAME COLUMN "+column+"_fuera TO "+column) }
}

// revienta hace que leer filas de la tabla falle, sin romper las consultas que solo la nombran.
func (f *fixture) revienta(t *testing.T, table string) func() {
	t.Helper()
	f.sql(t, `CREATE OR REPLACE FUNCTION revienta() RETURNS boolean LANGUAGE plpgsql VOLATILE AS $$ BEGIN RAISE EXCEPTION 'reventado'; END $$`)
	f.sql(t, "ALTER TABLE "+table+" RENAME TO "+table+"_fuera")
	f.sql(t, "CREATE VIEW "+table+" AS SELECT * FROM "+table+"_fuera WHERE revienta()")
	return func() {
		f.sql(t, "DROP VIEW "+table)
		f.sql(t, "ALTER TABLE "+table+"_fuera RENAME TO "+table)
	}
}

func asJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

// incompletas son los nombres de `incomplete` de una respuesta.
func incompletas(obj map[string]any) []string {
	var out []string
	list, _ := obj["incomplete"].([]any)
	for _, v := range list {
		out = append(out, v.(string))
	}
	return out
}

const noSeLeyo = "No se pudo leer lo que pides"

// Las puertas comunes ya contestan 500 cuando la ruta lleva la organización y hay token: aquí van las lecturas que hace la
// propia ruta, sin sesión o detrás de esas puertas.
func TestBuscarLoPedidoQueFallaNoDiceQueNoExiste(t *testing.T) {
	f := setup(t)
	cs := conv.New(f.pool, f.q)
	f.a.SetTools(api.Tools{SearchDB: f.pool, Conv: cs})
	f.withIssues()
	f.withCommunity()
	f.withWiki()
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.OrgRead, authz.UserRead)
	const pub = "/api/v1/projects/acme/abierto"

	for _, c := range []struct{ table, path, token string }{
		{"organizations", pub, ""},
		{"organizations", pub + "/issues", ""},
		{"organizations", pub + "/stats", ""},
		{"organizations", "/api/v1/orgs/acme/projects", ""},
		{"organizations", "/api/v1/user/red-projects?org=acme", tok},
		{"projects", pub, ""},
		{"projects", pub + "/stats", ""},
	} {
		back := f.sinTabla(t, c.table)
		code, obj, _ := f.send("GET", c.path, c.token, "")
		back()
		if code != 500 || !strings.Contains(asJSON(obj), noSeLeyo) {
			t.Errorf("%s sin %s: %d %v", c.path, c.table, code, obj)
		}
	}
	// Las búsquedas leen antes qué proyectos se ven: aquí solo falla la lectura de la organización pedida.
	for _, path := range []string{"/api/v1/search/questions?q=guia&org=acme", "/api/v1/search/change-comments?q=guia%20org:acme", "/api/v1/search/wiki?q=guia&org=acme"} {
		back := f.sinColumna(t, "organizations", "website")
		code, obj, _ := f.send("GET", path, tok, "")
		back()
		if code != 500 || !strings.Contains(asJSON(obj), noSeLeyo) {
			t.Errorf("%s: %d %v", path, code, obj)
		}
	}
	// Lo que de verdad no existe sigue siendo un 404, también con un nombre que la base no admite.
	for _, path := range []string{"/api/v1/projects/acme/no-esta", "/api/v1/orgs/nadie/projects", "/api/v1/projects/%ff/x"} {
		if code, obj, _ := f.send("GET", path, "", ""); code != 404 {
			t.Errorf("%s: %d %v", path, code, obj)
		}
	}
}

func TestEquipoQueNoSePuedeLeerNoEsInexistente(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, Accounts: f.acc, BaseURL: "https://hub.example.com", DB: f.pool, SecretKey: testSecretKey})
	f.h = f.a
	tok := f.token(t, f.ana, f.ana, authz.OrgRead)
	f.sinTabla(t, "teams")
	code, obj, _ := f.send("PATCH", "/api/v1/orgs/acme/teams/uno", tok, `{}`)
	if code != 500 || !strings.Contains(asJSON(obj), noSeLeyo) {
		t.Fatalf("equipo: %d %v", code, obj)
	}
}

func TestWebhookQueNoSePuedeLeerNoEsInexistente(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.projectRole(t, f.pub, f.ana, "maintainer")
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectSettings)
	rv := newRecv()
	t.Cleanup(rv.srv.Close)
	const base = "/api/v1/projects/acme/abierto/webhooks"
	code, obj, _ := f.send("POST", base, admin, `{"name":"uno","url":"`+rv.srv.URL+`","events":["*"]}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	hook, _ := obj["id"].(string)
	if hook == "" {
		inner, _ := obj["webhook"].(map[string]any)
		hook, _ = inner["id"].(string)
	}
	for _, c := range []struct{ table, path string }{
		{"webhooks", base + "/" + hook},
		{"webhook_deliveries", base + "/" + hook + "/deliveries/00000000-0000-0000-0000-000000000001"},
	} {
		back := f.sinTabla(t, c.table)
		code, obj, _ := f.send("GET", c.path, admin, "")
		back()
		if code != 500 {
			t.Errorf("sin %s: %d %v", c.table, code, obj)
		}
	}
}

// propuestaConTodo es newAutoAPI con etiquetas y con issues: la propuesta 1 de «abierto», su autor (beto) y quien une (ana).
func propuestaConTodo(t *testing.T) (f *fixture, landTok, betoTok string) {
	t.Helper()
	f = setup(t)
	cs := conv.New(f.pool, f.q)
	ls := labels.New(f.q, cs)
	svc := proposals.New(f.pool, f.q, &apiTrunkJig{trunks: map[string]*apiTrunk{}}, cs, nil)
	cs.Register(svc.Kind())
	svc.SetAccess(authz.New(f.q))
	svc.SetCommunity(community.New(f.pool, f.q))
	svc.SetTrunkSyncInline(true)
	f.a.SetTools(api.Tools{Conv: cs, Labels: ls})
	f.a.SetProposals(api.ProposalTools{Props: svc})
	f.a.SetIssues(api.IssueTools{Issues: issues.New(f.pool, f.q, cs, ls), Conv: cs, Labels: ls})
	f.projectRole(t, f.pub, f.ana, "maintainer")
	landTok = f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	betoTok = f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectPropose, authz.ProjectLand)
	code, o, _ := f.send("POST", autoBase, betoTok, `{"title":"Una guía","files":[{"path":"docs/guia.md","content":"# Guía\n"}]}`)
	if code != 201 {
		t.Fatalf("proponer: %d %v", code, o)
	}
	return f, landTok, betoTok
}

func TestDetalleDePropuestaDiceLoQueNoPudoLeer(t *testing.T) {
	a, landTok, betoTok := propuestaConTodo(t)
	if code, o, _ := a.send("GET", autoBase+"/1", landTok, ""); code != 200 || o["incomplete"] != nil {
		t.Fatalf("con todo en su sitio: %d %v", code, o)
	}
	check := func(table string, parts ...string) {
		t.Helper()
		back := a.sinTabla(t, table)
		defer back()
		code, o, _ := a.send("GET", autoBase+"/1", landTok, "")
		if code != 200 {
			t.Errorf("sin %s: %d %v", table, code, o)
			return
		}
		for _, part := range parts {
			if !slices.Contains(incompletas(o), part) {
				t.Errorf("sin %s falta «%s» en incomplete: %v", table, part, o["incomplete"])
			}
		}
	}
	check("proposal_changes", "los cambios")
	check("proposal_auto_merges", "la unión pedida")
	check("label_applications", "las etiquetas")
	check("milestones", "el hito")

	// Lo que las comprobaciones miran antes de calcularse: cuánto pesa la versión.
	back := a.sinColumna(t, "proposal_changes", "purged_bytes")
	code, o, _ := a.send("GET", autoBase+"/1", landTok, "")
	back()
	if code != 200 || !slices.Contains(incompletas(o), "las comprobaciones") {
		t.Errorf("sin poder comprobar: %d %v", code, o)
	}

	// En la lista, las marcas que no se pueden leer se dicen en cada propuesta.
	inList := func(part string, back func()) {
		t.Helper()
		code, o, _ := a.send("GET", autoBase, landTok, "")
		back()
		data, _ := o["data"].([]any)
		if code != 200 || len(data) != 1 || !slices.Contains(incompletas(data[0].(map[string]any)), part) {
			t.Errorf("lista sin «%s»: %d %v", part, code, o)
		}
	}
	inList("las comprobaciones", a.revienta(t, "proposal_checks"))
	inList("la revisión", a.sinColumna(t, "proposal_verdicts", "limited"))

	if code, o, _ := a.send("POST", autoBase+"/1/close", betoTok, ""); code != 200 {
		t.Fatalf("cerrar: %d %v", code, o)
	}
	check("conv_comments", "el texto", "los comentarios")
}

func TestEscribirUnaPropuestaYNoPoderReleerlaNoDevuelveUnaEnBlanco(t *testing.T) {
	a := newAutoAPI(t)
	// Al cambiar de estado la propuesta deja de encontrarse por su número: se escribe y no se puede releer.
	a.sql(t, `CREATE FUNCTION pierde() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN NEW.number := OLD.number + 1000; RETURN NEW; END $$`)
	lose := func() {
		a.sql(t, `CREATE TRIGGER pierde BEFORE UPDATE ON proposals FOR EACH ROW WHEN (OLD.state IS DISTINCT FROM NEW.state OR OLD.draft IS DISTINCT FROM NEW.draft) EXECUTE FUNCTION pierde()`)
	}
	found := func() {
		a.sql(t, `DROP TRIGGER pierde ON proposals`)
		a.sql(t, `UPDATE proposals SET number = 1`)
	}
	for _, step := range []struct{ action, said string }{
		{"draft", "El cambio de borrador se guardó"},
		{"close", "La propuesta se cerró"},
		{"reopen", "La propuesta se reabrió"},
	} {
		lose()
		code, o, _ := a.send("POST", autoBase+"/1/"+step.action, a.betoTok, "")
		found()
		if code != 500 || !strings.Contains(asJSON(o), step.said+", pero no se pudo leer de vuelta") {
			t.Errorf("%s: %d %v", step.action, code, o)
		}
	}
}

func TestDetalleDeIssueDiceLoQueNoPudoLeer(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	const priv = "/api/v1/projects/acme/cerrado"
	if code, o, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, o)
	}
	check := func(part string, back func()) {
		t.Helper()
		code, o, _ := f.send("GET", priv+"/issues/1", ana, "")
		back()
		if code != 200 || !slices.Contains(incompletas(o), part) {
			t.Errorf("sin «%s»: %d %v", part, code, o)
		}
	}
	check("lo entregado", f.sinTabla(t, "issue_land_links"))
	check("su sitio en la cola", f.sinTabla(t, "issue_queue"))
	check("si se transfirió", f.sinColumna(t, "issue_transfers", "transferred_by"))
}

func TestTomarDeLaColaAvisaDeLoQueNoVaEnElEncargo(t *testing.T) {
	for _, c := range []struct{ table, column, said string }{
		{"swarm_notes", "", "no se pudieron leer las notas"},
		{"agent_questions", "fallback", "no se pudieron leer las respuestas"},
		{"issue_parents", "position", "no se pudo leer de qué es parte"},
	} {
		t.Run(c.table, func(t *testing.T) {
			f := setup(t)
			f.withIssues()
			f.projectRole(t, f.priv, f.bot, "contributor")
			ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
			bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
			const priv = "/api/v1/projects/acme/cerrado"
			if code, o, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
				t.Fatalf("crear: %d %v", code, o)
			}
			if code, o, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{}`); code != 204 {
				t.Fatalf("poner: %d %v", code, o)
			}
			if c.column == "" {
				f.sinTabla(t, c.table)
			} else {
				f.sinColumna(t, c.table, c.column)
			}
			code, o, _ := f.send("POST", priv+"/queue/next", bot, "")
			brief, _ := o["brief"].(string)
			if code != 200 || o["taken"] != true || !strings.Contains(brief, c.said) {
				t.Fatalf("tomar sin %s: %d %v", c.table, code, o)
			}
		})
	}
}

func TestEscribirAvisaDeLoQueNoSePudoMirar(t *testing.T) {
	f := setup(t)
	var sent []map[string]any
	f.a.SetTools(api.Tools{JD: commitJig(t, &sent), SearchDB: f.pool, Conv: conv.New(f.pool, f.q)})
	f.withIssues()
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand, authz.ProjectPropose)
	f.sinTabla(t, "swarm_notes")
	f.sinTabla(t, "path_intents")
	code, body := f.commit(tok, "", `{"base_tx":5,"motive":"pone al día la guía","files":[{"path":"README.md","content":"# Hola\n"}]}`)
	for _, said := range []string{"tronco está en rojo", "las notas que otros dejaron", "alguien más avisó"} {
		if code >= 300 || !strings.Contains(body, said) {
			t.Errorf("falta «%s»: %d %s", said, code, body)
		}
	}
}

func TestAvisarDeUnaRutaDiceSiNoSePudieronLeerLasNotas(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{JD: fakeJigd(t, jigHandler), SearchDB: f.pool, Conv: conv.New(f.pool, f.q)})
	f.withIssues()
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	f.sinTabla(t, "swarm_notes")
	code, o, _ := f.send("POST", "/api/v1/projects/acme/cerrado/path-intents", ana, `{"path":"src/pagos"}`)
	if code != 200 || !slices.Contains(incompletas(o), "las notas de la ruta") {
		t.Fatalf("avisar: %d %v", code, o)
	}
}

func TestLoQueEsperaPorMiNoSaleVacioSiFalla(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.a.SetProposals(api.ProposalTools{Props: proposals.New(f.pool, f.q, &apiJig{}, conv.New(f.pool, f.q), nil)}) // /user/waiting
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	if code, o, _ := f.send("GET", "/api/v1/user/waiting", ana, ""); code != 200 {
		t.Fatalf("con todo en su sitio: %d %v", code, o)
	}
	f.sinColumna(t, "organizations", "website")
	if code, o, _ := f.send("GET", "/api/v1/user/waiting", ana, ""); code != 500 {
		t.Fatalf("espera sin poder leer las organizaciones: %d %v", code, o)
	}
}

func TestMiCuentaDiceSiNoSePudieronLeerLasOrganizaciones(t *testing.T) {
	f := setup(t)
	ana := f.token(t, f.ana, f.ana, authz.UserRead, authz.OrgRead)
	f.sinTabla(t, "org_members")
	code, o, _ := f.send("GET", "/api/v1/user", ana, "")
	if code != 200 || !slices.Contains(incompletas(o), "tus organizaciones") {
		t.Fatalf("mi cuenta: %d %v", code, o)
	}
}

func TestSaludSinPoderLeerLaLicenciaNoDiceQueFalta(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	f.sinTabla(t, "project_facets")
	if code, o, _ := f.send("GET", "/api/v1/projects/acme/abierto/community-health", "", ""); code != 500 {
		t.Fatalf("salud: %d %v", code, o)
	}
}

func TestCorridasSinJigNiNadaPropioNoSaleVacia(t *testing.T) {
	f := setup(t)
	f.withToolsJig(t, func(string, map[string]any) (any, string) { return nil, "Internal" })
	code, o, _ := f.send("GET", "/api/v1/projects/acme/abierto/verification/runs", "", "")
	if code == 200 {
		t.Fatalf("sin poder preguntar, una lista vacía diría que no se probó: %d %v", code, o)
	}
}
