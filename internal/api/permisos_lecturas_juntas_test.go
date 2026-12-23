package api_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
)

// juntas pide varias lecturas a la vez y devuelve el estado, los resultados y el texto de cada uno sin el id de la petición.
func (f *fixture) juntas(token, extra string, gets ...string) (int, []map[string]any, []string) {
	code, obj, _ := f.send("GET", "/api/v1/batch?"+url.Values{"get": gets}.Encode()+extra, token, "")
	list, _ := obj["results"].([]any)
	var out []map[string]any
	var bodies []string
	for _, x := range list {
		item := x.(map[string]any)
		if body, ok := item["body"].(map[string]any); ok {
			if e, ok := body["error"].(map[string]any); ok {
				delete(e, "request_id")
			}
		}
		b, _ := json.Marshal(item["body"])
		out, bodies = append(out, item), append(bodies, string(b))
	}
	return code, out, bodies
}

// Las lecturas juntas, en tabla: cada elemento de quien no puede leer el proyecto contesta lo mismo que uno que no existe, sin
// haberle preguntado nada a jig, también las que juntan varias cosas (contexto y pruebas relacionadas).
func TestPermisosDeLecturasJuntasEnTabla(t *testing.T) {
	n := nadaQueVer(t)
	n.a.SetBatchDispatch(n.a)

	reads := []string{
		"", "/card", "/tree", "/file?path=secreto.go", "/blame?path=secreto.go", "/files?q=secreto", "/languages",
		"/related-files?path=secreto.go", "/related-tests?path=secreto.go", "/context?q=Secreto", "/context?path=secreto.go",
		"/context?issue=1", "/symbols?q=Secreto", "/symbols/outline?path=secreto.go", "/symbols/definition?name=Secreto", "/symbols/calls?name=Secreto", "/symbols/source?path=secreto.go&name=Secreto",
		"/changes", "/changes/2", "/changes/2/diff", "/changes/2/reviews", "/changes/2/missing", "/changed?since=1",
		"/codeowners", "/compare?from=1&to=2", "/path-authors?path=secreto.go", "/path-owners?path=secreto.go",
		"/line-history?path=secreto.go&from=1&to=2", "/line-mentions?path=secreto.go", "/text-history?path=secreto.go&text=Secreto",
		"/todos", "/trunk", "/trunks", "/issues", "/issues/1", "/proposals", "/proposals/1",
		"/verification/path-failures?path=secreto.go",
	}
	const size = 10
	for _, who := range n.blind {
		for from := 0; from < len(reads); from += size {
			var closed, ghost []string
			for _, r := range reads[from:min(from+size, len(reads))] {
				closed, ghost = append(closed, "/projects/acme/cerrado"+r), append(ghost, "/projects/acme/noexiste"+r)
			}
			code, got, bodies := n.juntas(who.token, "", closed...)
			gcode, want, ghosted := n.juntas(who.token, "", ghost...)
			if who.token == "" {
				if code != 401 || gcode != 401 || len(got) != 0 {
					t.Errorf("%s: %d / %d %v", who.who, code, gcode, got)
				}
				continue
			}
			if code != 200 || gcode != 200 || len(got) != len(closed) || len(want) != len(closed) {
				t.Fatalf("%s: %d %v / %d %v", who.who, code, got, gcode, want)
			}
			for i := range closed {
				same := strings.ReplaceAll(ghosted[i], "noexiste", "cerrado")
				if got[i]["status"] != want[i]["status"] || bodies[i] != same {
					t.Errorf("%s: %s se distingue de lo que no existe: %v %s / %v %s", who.who, closed[i], got[i]["status"], bodies[i], want[i]["status"], same)
				}
				if status, _ := got[i]["status"].(float64); status < 400 {
					t.Errorf("%s: %s contestó %v: %s", who.who, closed[i], got[i]["status"], bodies[i])
				}
			}
		}
	}
	if asked := n.asked.Load(); asked != 0 {
		t.Errorf("jig recibió %d peticiones de quien no podía", asked)
	}

	// Las búsquedas de toda la instalación, juntas, tampoco lo nombran.
	for _, who := range n.blind {
		if who.token == "" {
			continue
		}
		_, got, bodies := n.juntas(who.token, "", "/search/code?q=Secreto", "/search/files?q=secreto", "/search/definition?name=Secreto",
			"/search/uses?name=Secreto", "/search/issues?q=secreto")
		for i, b := range bodies {
			if strings.Contains(b, `"cerrado"`) || strings.Contains(b, "secreto.go") {
				t.Errorf("%s: %v: %s", who.who, got[i]["get"], b)
			}
		}
	}

	// Quien sí puede leerlo lo recibe: la tabla no pasa por estar todo cerrado.
	code, got, bodies := n.juntas(n.readOnly, "", "/projects/acme/cerrado/file?path=secreto.go")
	if code != 200 || len(got) != 1 || got[0]["status"] != float64(200) || !strings.Contains(bodies[0], "Secreto") {
		t.Errorf("con permiso: %d %v", code, got)
	}
}

// En un proyecto público, lo de los miembros (notas, quién está, aprobaciones retenidas) no sale por juntar lecturas, y las
// claves van tapadas igual que al pedir el contexto suelto.
func TestLoDeMiembrosNoSaleJunto(t *testing.T) {
	n := nadaQueVer(t)
	f := n.fixture
	// Otro jig de pruebas pide otra API: SetTools registra las rutas y solo se llama una vez.
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", TokenPerMinute: 100000, AnonPerMinute: 100000})
	f.h = f.a
	f.a.SetBatchDispatch(f.a)
	f.withIssues()
	files := map[string]string{"pago/cobro.go": "package pago\n\n// CobrarPedido cobra.\nfunc CobrarPedido() {\n\tkey := \"AKIA" + "Q7RXM2PL9KD4WZTN\"\n\t_ = key\n}\n"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea el cobro", Task: "t1", Files: files}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	member := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	if code, obj, _ := f.send("POST", "/api/v1/projects/acme/abierto/agent-notes", member, `{"text":"nota-interna del cobro","path":"pago/cobro.go"}`); code != 201 {
		t.Fatalf("nota: %d %v", code, obj)
	}
	const pack, authors = "/projects/acme/abierto/context?q=CobrarPedido", "/projects/acme/abierto/path-authors?path=pago/cobro.go"
	for _, c := range []struct {
		who, token string
		member     bool
	}{
		{"miembro", member, true},
		{"de otra organización", n.outside, false},
		{"miembro con un token limitado a otro proyecto", n.blind[3].token, true},
	} {
		// El token limitado lo está precisamente a «abierto»: ahí es como su titular.
		code, got, bodies := f.juntas(c.token, "", pack, authors)
		if code != 200 || len(got) != 2 {
			t.Fatalf("%s: %d %v", c.who, code, got)
		}
		for i := range got {
			if got[i]["status"] != float64(200) {
				t.Fatalf("%s: %v", c.who, got[i])
			}
			if strings.Contains(bodies[i], "nota-interna") != c.member {
				t.Errorf("%s: las notas son de los miembros: %s", c.who, bodies[i])
			}
			if strings.Contains(bodies[i], `"limited":true`) == c.member {
				t.Errorf("%s: limited: %s", c.who, bodies[i])
			}
			if strings.Contains(bodies[i], "Q7RXM2PL") {
				t.Errorf("%s: la clave va tapada: %s", c.who, bodies[i])
			}
		}
	}

	// Lo retenido no se puede pedir junto, exista o no el proyecto.
	for _, p := range []string{"abierto", "cerrado", "noexiste"} {
		_, got, bodies := f.juntas(n.outside, "", "/projects/acme/"+p+"/approvals", "/projects/acme/"+p+"/approvals/x/diff")
		for i := range got {
			if got[i]["status"] != float64(400) || !strings.Contains(bodies[i], "not_batchable") {
				t.Errorf("%s: %v %s", p, got[i]["status"], bodies[i])
			}
		}
	}
}

// Los topes de número y tamaño, y lo que no es una lectura que se pueda juntar.
func TestTopesDeLasLecturasJuntas(t *testing.T) {
	f := setup(t)
	f.a.SetBatchDispatch(f.a)
	fj := fakejigd.New(t, fakejigd.Repo{Project: "abierto", Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1",
		Files: map[string]string{"grande.txt": strings.Repeat("linea\n", 2000)}}}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead)

	many := make([]string, 11)
	for i := range many {
		many[i] = "/user"
	}
	for _, c := range []struct {
		name, extra string
		gets        []string
	}{
		{"once lecturas", "", many},
		{"max_bytes por debajo", "&max_bytes=4095", many[:1]},
		{"max_bytes por encima", "&max_bytes=262145", many[:1]},
	} {
		if code, got, _ := f.juntas(tok, c.extra, c.gets...); code != 400 || len(got) != 0 {
			t.Errorf("%s: %d %v", c.name, code, got)
		}
	}

	for _, c := range []struct{ get, code string }{
		{"/projects/acme/abierto/changed?since=1&wait=30", "not_batchable"},
		{"/batch?get=/user", "not_batchable"},
		{"/user/tokens", "not_batchable"},
		{"https://otro.example.com/api/v1/user", "invalid_request"},
		{"//otro.example.com/user", "invalid_request"},
		{"/projects/acme/abierto/%2e%2e/cerrado", "invalid_request"},
	} {
		_, got, bodies := f.juntas(tok, "", c.get)
		if len(got) != 1 || got[0]["status"] != float64(400) || !strings.Contains(bodies[0], `"`+c.code+`"`) {
			t.Errorf("%s: %v %v", c.get, got, bodies)
		}
	}

	_, got, _ := f.juntas(tok, "&max_bytes=4096", "/projects/acme/abierto/file?path=grande.txt")
	if len(got) != 1 || got[0]["skipped"] != "no_cabe" || got[0]["body"] != nil {
		t.Errorf("lo que no cabe no va: %v", got)
	}
}

// Cada lectura de dentro gasta del mismo cupo que suelta: juntarlas no lo estira.
func TestCupoDeLasLecturasJuntas(t *testing.T) {
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", TokenPerMinute: 3})
	f.h = f.a
	f.a.SetBatchDispatch(f.a)
	tok := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.UserRead)
	code, got, _ := f.juntas(tok, "", "/user", "/user", "/user", "/user", "/user")
	if code != 200 || len(got) != 5 {
		t.Fatalf("%d %v", code, got)
	}
	for i, want := range []float64{200, 200, 429, 429, 429} {
		if got[i]["status"] != want {
			t.Errorf("lectura %d: %v, quería %v", i, got[i]["status"], want)
		}
	}
}
