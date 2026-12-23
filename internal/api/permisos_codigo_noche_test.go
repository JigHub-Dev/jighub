package api_test

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// sinAcceso es el montaje de las tablas de permisos de Código (API y /mcp): el proyecto cerrado con contenido en un jigd de
// juguete que cuenta lo que le piden, y quienes no lo pueden leer.
type sinAcceso struct {
	*fixture
	asked    *atomic.Int64
	blind    []struct{ who, token string } // el primero es el anónimo
	outside  string                        // de otra organización
	readOnly string                        // de Ana, que mantiene el cerrado, solo para leer
}

// conTodasLasRutas monta lo que nadaQueVer no monta: las tablas preguntan también por issues, propuestas, wiki, discusiones y
// versiones. Lo llama cada tabla, no nadaQueVer, que otras pruebas completan a su manera.
func (n sinAcceso) conTodasLasRutas(t *testing.T) {
	t.Helper()
	n.withIssues()
	n.a.SetProposals(api.ProposalTools{Props: proposals.New(n.pool, n.q, &apiJig{}, conv.New(n.pool, n.q), nil)})
	n.withWiki()
	n.withReleases(t)
	n.a.SetCommunity(api.CommunityTools{Com: community.New(n.pool, n.q)})
}

func nadaQueVer(t *testing.T) sinAcceso {
	t.Helper()
	f := setup(t)
	ctx := context.Background()
	// Sin tope de ritmo: la tabla hace cientos de peticiones desde la misma dirección.
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", TokenPerMinute: 100000, AnonPerMinute: 100000})
	f.h = f.a

	asked := new(atomic.Int64)
	files := map[string]string{"secreto.go": "package secreto\n\nfunc Secreto() {}\n"}
	after := map[string]string{"secreto.go": "package secreto\n\nfunc Secreto(n int) {}\n"}
	fj := fakejigd.New(t, fakejigd.Repo{Project: "cerrado",
		Versions: []fakejigd.Version{{Agent: "ana", Motive: "crea", Task: "t1", Files: files}, {Agent: "ana", Motive: "pide n", Task: "t2", Files: after}},
		Answer: func(_ string, args map[string]any) (any, *jigd.Error, bool) {
			asked.Add(1)
			// El jigd falso contesta con su único repositorio pregunten por el que pregunten: «abierto» no tiene ese código.
			if name, _ := args["project"].(string); name != "" && name != "cerrado" {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}, true
			}
			return nil, nil, false
		}})
	f.a.SetTools(api.Tools{JD: fj.Client, SearchDB: f.pool})

	other, err := f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: other.ID, UserID: outsider.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}

	all := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectSettings, authz.UserRead, authz.OrgRead}
	limited, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "solo", Permissions: all, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	outside := f.token(t, outsider, outsider, all...)
	blind := []struct{ who, token string }{
		{"sin token", ""},
		{"de la organización sin acceso", f.token(t, f.beto, f.beto, all...)},
		{"de otra organización", outside},
		{"token limitado a otro proyecto", limited},
		{"agente sin acceso", f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.UserRead, authz.OrgRead)},
	}
	readOnly := f.token(t, f.ana, f.ana, authz.ProjectRead)

	return sinAcceso{fixture: f, asked: asked, blind: blind, outside: outside, readOnly: readOnly}
}

// Las rutas de Código de la API, en tabla: quien no puede no recibe contenido, recuentos ni existencia. La respuesta a un
// proyecto que no puede leer es la misma que a uno que no existe (estado, código y texto), sin nada más en el cuerpo y sin
// haberle preguntado nada a jig.
func TestPermisosDeCodigoEnTabla(t *testing.T) {
	n := nadaQueVer(t)
	n.conTodasLasRutas(t)
	f, asked, blind, outside, readOnly := n.fixture, n.asked, n.blind, n.outside, n.readOnly

	// gate: "" basta con leer; "land" pide más que leer; "write" escribe (leer no basta).
	routes := []struct{ method, path, body, gate string }{
		{"GET", "/comparison?with=acme/abierto", "", ""},
		{"GET", "/comparison?with=acme/abierto&path=secreto.go", "", ""},
		{"GET", "/files?q=secreto", "", ""},
		{"GET", "/languages", "", ""},
		{"GET", "/related-files?path=secreto.go", "", ""},
		{"GET", "/related-tests?path=secreto.go", "", ""},
		{"GET", "/context?q=Secreto", "", ""},
		{"GET", "/path-owners?path=secreto.go", "", ""},
		{"GET", "/codeowners", "", ""},
		{"GET", "/codeowners?coverage=true", "", ""},
		{"GET", "/config-check", "", ""},
		{"GET", "/card", "", ""},
		{"GET", "/link-check", "", ""},
		{"GET", "/todos", "", ""},
		{"GET", "/line-mentions?path=secreto.go", "", ""},
		{"GET", "/deleted-files", "", ""},
		{"GET", "/size", "", ""},
		{"GET", "/most-changed", "", ""},
		{"GET", "/path-authors?path=secreto.go", "", ""},
		{"GET", "/tree?changes=true", "", ""},
		{"GET", "/changes?paths=true", "", ""},
		{"GET", "/line-history?path=secreto.go&from=1&to=2", "", ""},
		{"GET", "/text-history?path=secreto.go&text=Secreto", "", ""},
		{"GET", "/blame?path=secreto.go&follow_moves=true", "", ""},
		{"GET", "/compare?from=1&to=2&path=secreto.go", "", ""},
		{"GET", "/compare/patch?from=1&to=2", "", ""},
		{"GET", "/changes/2/patch?path=secreto.go", "", ""},
		{"GET", "/changes/2/review-summary", "", ""},
		{"GET", "/compare/review-summary?from=1&to=2", "", ""},
		{"GET", "/proposals/1/review-summary", "", ""},
		{"GET", "/symbols?q=Secreto", "", ""},
		{"GET", "/symbols?q=Secreto&trunk=otro", "", ""},
		{"GET", "/symbols/outline?path=secreto.go", "", ""},
		{"GET", "/symbols/definition?name=Secreto", "", ""},
		{"GET", "/dependencies/review?change=2", "", ""},
		{"GET", "/dependencies/review?proposal=1", "", ""},
		{"GET", "/dependencies/dependents", "", ""},
		{"GET", "/archive/main.tar.gz", "", ""},
		{"GET", "/archive/main.tar.gz.sha256?trunk=otro", "", ""},
		{"GET", "/file?path=secreto.go&format=sha256", "", ""},
		{"GET", "/analysis/findings?at=2", "", "land"},
		{"GET", "/analysis/findings?range=1..2", "", "land"},
		{"GET", "/analysis/thresholds", "", "land"},
		{"GET", "/analysis/follow", "", "land"},
		{"GET", "/badges/publication", "", "land"},
		{"POST", "/restore", `{"path":"secreto.go","tx":1}`, "write"},
		{"POST", "/move", `{"path":"secreto.go","to":"otro.go"}`, "write"},
		{"POST", "/commits", `{"message":"x","files":[{"path":"secreto.go","edits":[{"old":"a","new":"b"}]}]}`, "write"},
		{"PUT", "/changes/2/format-only", "", "write"},
		{"DELETE", "/changes/2/format-only", "", "write"},
		{"PUT", "/analysis/thresholds", `{}`, "write"},
		{"DELETE", "/analysis/thresholds", "", "write"},
		{"PUT", "/analysis/follow", `{"follow":true}`, "write"},
		{"POST", "/analysis/findings/dismiss", `{"ids":[]}`, "write"},
		{"PUT", "/badges/publication", `{"badge":"coverage","published":true}`, "write"},
		{"POST", "/badges/key", "", "write"},
		{"DELETE", "/badges/key", "", "write"},
	}

	answer := func(method, path, token, body string) (int, string, string, int) {
		code, obj, _ := f.send(method, path, token, body)
		kind := errCode(obj)
		e, _ := obj["error"].(map[string]any)
		msg, _ := e["message"].(string)
		return code, kind, msg, len(obj)
	}
	// hidden comprueba que path (que nombra el proyecto cerrado) responde como si nombrara uno que no existe.
	hidden := func(who, token, method, path, body string) {
		t.Helper()
		ghost := strings.NewReplacer("acme/cerrado", "acme/noexiste", "acme%2Fcerrado", "acme%2Fnoexiste").Replace(path)
		code, kind, msg, keys := answer(method, path, token, body)
		gcode, gkind, gmsg, _ := answer(method, ghost, token, body)
		if code != gcode || kind != gkind || msg != gmsg {
			t.Errorf("%s: %s %s se distingue de lo que no existe: %d %s %q / %d %s %q", who, method, path, code, kind, msg, gcode, gkind, gmsg)
		}
		anonymous := token == "" && code == 401
		// El lado que se nombra con `with=` dice lo suyo (comparar.ErrNoProject); los demás, lo de la ruta.
		missing := code == 404 && strings.HasPrefix(msg, "No existe ese proyecto o no ")
		if (!anonymous && !missing) || keys != 1 {
			t.Errorf("%s: %s %s: %d %s %q (%d campos)", who, method, path, code, kind, msg, keys)
		}
	}

	for _, r := range routes {
		for _, who := range blind {
			hidden(who.who, who.token, r.method, "/api/v1/projects/acme/cerrado"+r.path, r.body)
		}
		if r.gate == "" {
			continue
		}
		// Con token de solo lectura, ni en el suyo ni en el público; y otra organización tampoco en el público.
		for _, project := range []string{"cerrado", "abierto"} {
			if code, kind, msg, _ := answer(r.method, "/api/v1/projects/acme/"+project+r.path, readOnly, r.body); code != 403 {
				t.Errorf("solo lectura: %s %s en %s: %d %s %q", r.method, r.path, project, code, kind, msg)
			}
		}
		// Proponer en un proyecto público lo puede cualquiera con cuenta: restaurar, mover y enviar quedan como propuesta.
		if r.gate == "land" || strings.HasPrefix(r.path, "/analysis") || strings.HasPrefix(r.path, "/badges") {
			if code, kind, msg, _ := answer(r.method, "/api/v1/projects/acme/abierto"+r.path, outside, r.body); code != 403 {
				t.Errorf("de otra organización: %s %s en el público: %d %s %q", r.method, r.path, code, kind, msg)
			}
		}
	}

	// Comparación y «afectados» con un lado ilegible: el proyecto va en la consulta.
	for _, path := range []string{
		"/api/v1/projects/acme/abierto/comparison?with=acme/cerrado",
		"/api/v1/projects/acme/abierto/comparison?with=acme/cerrado&path=secreto.go",
		"/api/v1/projects/acme/abierto/comparison?with=acme/cerrado&stat=true",
		"/api/v1/search/impact?project=acme/cerrado&change=2",
		"/api/v1/search/impact?project=acme/cerrado&proposal=1",
		"/api/v1/search/definition?name=Secreto&project=acme/cerrado&path=secreto.go",
		"/api/v1/search/uses?name=Secreto&project=acme/cerrado",
	} {
		for _, who := range blind {
			hidden(who.who, who.token, "GET", path, "")
		}
	}
	// Las búsquedas de toda la instalación acotadas a él: ni resultados, ni «sin buscar», ni recuentos que lo delaten.
	for _, q := range []struct{ route, query string }{
		{"/api/v1/search/code", "Secreto proyecto:acme/cerrado"},
		{"/api/v1/search/code", "Secreto proyecto:acme/cerrado tronco:otro"},
		{"/api/v1/search/files", "secreto proyecto:acme/cerrado"},
		{"/api/v1/search/changes", "ruta:secreto.go proyecto:acme/cerrado"},
	} {
		ghost := strings.Replace(q.query, "acme/cerrado", "acme/noexiste", 1)
		for _, who := range blind {
			code, obj, _ := f.send("GET", q.route+"?q="+url.QueryEscape(q.query), who.token, "")
			gcode, gobj, _ := f.send("GET", q.route+"?q="+url.QueryEscape(ghost), who.token, "")
			// El id de la petición cambia cada vez.
			for _, o := range []map[string]any{obj, gobj} {
				if e, ok := o["error"].(map[string]any); ok {
					delete(e, "request_id")
				}
			}
			got, _ := json.Marshal(obj)
			ghosted, _ := json.Marshal(gobj)
			want := strings.ReplaceAll(string(ghosted), "acme/noexiste", "acme/cerrado")
			if code != gcode || string(got) != want {
				t.Errorf("%s: %s %q se distingue de lo que no existe: %d %s / %d %s", who.who, q.route, q.query, code, got, gcode, want)
			}
		}
	}

	if n := asked.Load(); n != 0 {
		t.Errorf("jig recibió %d peticiones de quien no podía", n)
	}
}
