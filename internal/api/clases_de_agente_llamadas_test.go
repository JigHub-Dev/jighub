package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/analysis"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/boards"
	"jighub/internal/checks"
	"jighub/internal/claves"
	"jighub/internal/community"
	"jighub/internal/congelacion"
	"jighub/internal/conv"
	"jighub/internal/deployments"
	"jighub/internal/fragmentos"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/migrate"
	"jighub/internal/onboarding"
	"jighub/internal/packages"
	"jighub/internal/proposals"
	"jighub/internal/releases"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/tasks"
	"jighub/internal/trunks"
	"jighub/internal/webhooks"
	"jighub/internal/wiki"
)

// Las que la tabla marca y hoy no lo cumplen, con quién las lleva. Se quitan de aquí al arreglarlas: la prueba las exige.
var pendientesDeAgente = map[string]string{}

// mundo es el proyecto con todo montado, el agente mantenedor con todos los permisos marcables y quien responde por él, dueña
// de la organización.
type mundo struct {
	*fixture
	t        *testing.T
	bot      string // token del agente
	abiertas int    // propuestas que abrió propuesta(): cada una con su título, o sería la misma
	ana      string // token de quien responde por él
	com      *community.Service
	dep      *deployments.Service
	pkg      *packages.Service
}

// llama hace la petición y falla si no contesta want (0: cualquier 2xx). Un 403 porque al token le falta un permiso no prueba
// nada y también falla.
func (m *mundo) llama(tok, method, path, body string, want int) map[string]any {
	m.t.Helper()
	code, obj, _ := m.send(method, path, tok, body)
	raw, _ := json.Marshal(obj)
	switch {
	case want == 0 && (code < 200 || code > 299):
		m.t.Errorf("%s %s %s: se esperaba que pasara y contestó %d %s", method, path, body, code, raw)
	case want != 0 && code != want:
		m.t.Errorf("%s %s %s: se esperaba %d y contestó %d %s", method, path, body, want, code, raw)
	case want == 403 && slices.Contains(todosLosPermisos(), leFalta(obj)):
		m.t.Errorf("%s %s: el 403 es porque al token le falta un permiso, no por ser un agente: %s", method, path, raw)
	}
	return obj
}

// leFalta es el permiso que la respuesta dice que le falta al token. Si es uno que ningún token puede llevar, el 403 vale.
func leFalta(obj map[string]any) authz.Action {
	e, _ := obj["error"].(map[string]any)
	d, _ := e["details"].(map[string]any)
	p, _ := d["permission"].(string)
	if d["reason"] != "token_permission" {
		return ""
	}
	return authz.Action(p)
}

// purga elimina para siempre con el agente lo primero que haya en la papelera de base.
func (m *mundo) purga(base string) {
	m.t.Helper()
	list, _ := m.llama(m.ana, "GET", base, "", 0)["data"].([]any)
	if len(list) == 0 {
		m.t.Fatalf("la papelera %s está vacía", base)
	}
	m.llama(m.bot, "DELETE", fmt.Sprintf("%s/%v", base, list[0].(map[string]any)["id"]), "", 403)
}

func todosLosPermisos() []authz.Action {
	all := slices.Clone(authz.TokenGrantable)
	for _, a := range authz.TokenMarked {
		if !slices.Contains(all, a) {
			all = append(all, a)
		}
	}
	return all
}

func nuevoMundo(t *testing.T) *mundo {
	t.Helper()
	ctx := context.Background()
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.h = f.a

	cs := conv.New(f.pool, f.q)
	cs.Register(conv.Kind{Name: "discussion", Label: "discusión", Subscribable: true,
		Ref: func(k string) string { return "#" + k }, Path: func(k string) string { return "/discusiones/" + k }})
	ls := labels.New(f.q, cs)
	wh := webhooks.New(f.q, webhooks.Config{MasterKey: []byte("0123456789abcdef0123456789abcdef"), BaseURL: "https://hub.example.com", AllowPrivate: true})
	wh.Inline = true
	cs.SetHook(webhooks.Bridge{S: wh, Conv: cs}.Hook)
	iss := issues.New(f.pool, f.q, cs, ls)
	props := proposals.New(f.pool, f.q, &apiJig{}, cs, nil)
	cs.Register(props.Kind())
	props.SetAccess(authz.New(f.q))
	com := community.New(f.pool, f.q)
	access := func(_ context.Context, u store.User, _ store.Project) (bool, bool) {
		return u.ID == f.ana.ID || u.ID == f.bot.ID, u.ID == f.ana.ID || u.ID == f.bot.ID
	}
	com.SetAccess(access)
	cks := checks.New(f.pool, f.q)
	cks.OnReport = webhooks.Bridge{S: wh}.CheckReported
	tr := trunks.New(f.q, &markJig{max: 4})

	f.a.SetIssues(api.IssueTools{Issues: iss, Conv: cs, Labels: ls})
	f.a.SetProposals(api.ProposalTools{Props: props})
	jd := fakeJigd(t, jigHandler)
	secretos := tasks.NewSecrets(f.pool, f.q, authz.New(f.q), []byte("0123456789abcdef0123456789abcdef"))
	runs := tasks.NewRuns(tasks.RunsConfig{Pool: f.pool, Authz: authz.New(f.q), Jig: jd, Secrets: secretos, BaseURL: "https://hub.example.com", DataDir: t.TempDir()})
	f.a.SetTools(api.Tools{JD: jd, TaskRuns: runs, Conv: cs, Labels: ls, Reviews: review.New(f.q, cs), Webhooks: wh,
		Analysis: &analysis.Service{Q: f.q, Pool: f.pool, Checks: cks, OnAlert: webhooks.Bridge{S: wh}.AnalysisAlert}})
	f.a.SetChecks(api.CheckTools{Checks: cks})
	f.a.SetFreeze(congelacion.New(f.pool, authz.New(f.q)))
	f.a.SetMigrations(api.MigrationTools{Service: func() *migrate.Service { return &migrate.Service{} }})
	f.a.SetSecrets(&claves.Service{})
	f.a.SetAutomations(api.AutomationTools{Automations: automations.New(f.pool, f.q, authz.New(f.q), iss, ls, boards.New(f.pool, f.q, iss, ls), cs)})
	f.a.SetCommunity(api.CommunityTools{Com: com, Access: access, Pool: f.pool, Jig: marcadoresAPI{}})
	f.a.SetBoards(api.BoardTools{Boards: boards.New(f.pool, f.q, iss, ls), Access: boards.Access{Authz: authz.New(f.q)}})
	f.a.SetWiki(api.WikiTools{Wiki: wiki.New(f.q, conv.New(f.pool, f.q), authz.New(f.q), com)})
	f.a.SetReleases(api.ReleaseTools{
		Rels:    releases.New(f.q, relJig{}, tr, nil, t.TempDir()),
		Trunks:  tr,
		Refresh: func(context.Context, store.Project, uint64) bool { return true },
		Principal: func(context.Context, store.Project) (trunks.PrincipalState, error) {
			return trunks.PrincipalState{Tip: 6, Green: 6}, nil
		},
	})
	f.a.SetSites(api.SiteTools{
		URL:         func(label string) string { return "https://" + label + ".paginas.test" },
		Withdrawn:   func(context.Context, store.Project) (bool, error) { return false, nil },
		FolderCheck: func(context.Context, store.Project, string) (uint64, bool, error) { return 7, false, nil },
	})
	f.a.SetFragments(fragmentos.New(f.pool), nil)
	dep := f.withDeployments(t)
	pkgs := packages.New(f.pool, t.TempDir())
	f.a.SetPackages(api.PackageTools{Pkgs: pkgs, MayPublish: func(context.Context, authz.Actor, store.Project) error { return nil },
		Audit: func(context.Context, store.Project, string, string, map[string]any) {}})
	onb, err := onboarding.New(f.pool, fakeJigd(t, jigHandler), authz.New(f.q), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	f.a.SetTemplates(onb)

	for _, x := range []struct {
		u    store.User
		role string
	}{{f.ana, "owner"}, {f.bot, "maintainer"}} {
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: x.u.ID, Role: x.role}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []store.Project{f.pub, f.priv} {
		for _, u := range []store.User{f.ana, f.bot} {
			f.maintains(t, u, p)
		}
	}
	for tx := int64(1); tx <= 4; tx++ {
		if err := f.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: f.pub.ID, Tx: tx, Kind: "land", Agent: "beto",
			Motive: "cambio", Files: 1, LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	m := &mundo{fixture: f, t: t, com: com, dep: dep, pkg: pkgs}
	m.bot = f.token(t, f.bot, f.ana, todosLosPermisos()...)
	m.ana = f.token(t, f.ana, f.ana, todosLosPermisos()...)
	return m
}

const (
	proy  = "/api/v1/projects/acme/abierto"
	otroP = "/api/v1/projects/acme/cerrado"
)

var hueco = regexp.MustCompile(`\{[a-z_]+\}`)

// rellena pone en la dirección algo que tenga la forma de cada parámetro. Con esto basta para lo que se niega antes de buscar.
func rellena(path string) string {
	return hueco.ReplaceAllStringFunc(path, func(k string) string {
		switch k {
		case "{org}":
			return "acme"
		case "{project}":
			return "abierto"
		case "{number}", "{tx}":
			return "1"
		case "{id}":
			return uuid.NewString()
		case "{handle}", "{user}":
			return "beto"
		case "{format}":
			return "generic"
		case "{tag}":
			return "v1"
		case "{key}":
			return "abcdefghijklmnopqrstuv"
		}
		return "x"
	})
}

func num(obj map[string]any) string { return fmt.Sprintf("%.0f", obj["number"]) }

// etiquetasDePaquete: con «conservar las últimas 1» el hueco sin etiqueta es de la 1.1.0 y a la 1.0.0 la salva solo «estable». Un agente puede ponerle
// otra y quitar esa, no dejar la versión sin ninguna.
func etiquetasDePaquete(m *mundo) {
	m.t.Helper()
	ctx := context.Background()
	for _, x := range []struct{ version, tag string }{{"1.0.0", "estable"}, {"1.1.0", "latest"}, {"1.2.0", "latest"}} {
		file, err := m.pkg.Stage(ctx, m.org.ID, strings.NewReader("paquete "+x.version), 16, 1<<10)
		if err != nil {
			m.t.Fatal(err)
		}
		defer file.Discard()
		if _, _, err := m.pkg.Publish(ctx, packages.Publication{Project: m.pub, Format: packages.NPM, Name: "demo", Version: x.version,
			Filename: "demo-" + x.version + ".tgz", Tags: []string{x.tag}, By: m.fixture.ana.Handle, ByID: m.fixture.ana.ID, File: file}); err != nil {
			m.t.Fatal(err)
		}
	}
	pkg, err := m.pkg.Get(ctx, m.org.ID, packages.NPM, "demo")
	if err != nil {
		m.t.Fatal(err)
	}
	if err := m.pkg.SetKeep(ctx, m.pub, pkg, 1, authz.ActorOf(m.fixture.ana)); err != nil {
		m.t.Fatal(err)
	}
	const tags = proy + "/packages/npm/demo/tags/"
	m.llama(m.bot, "DELETE", tags+"estable", "", 403)
	m.llama(m.bot, "PUT", tags+"estable", `{"version":"1.2.0"}`, 403)
	m.llama(m.bot, "PUT", tags+"otra", `{"version":"1.0.0"}`, 0)
	m.llama(m.bot, "DELETE", tags+"estable", "", 0)
	m.llama(m.bot, "DELETE", tags+"otra", "", 403) // ahora es lo único que la salva
}

// Cada ruta que necesita algo montado: lo que afloja da 403 y, si la ruta también aprieta, lo que aprieta pasa.
var llamadasDeAgente = map[string]func(m *mundo){
	"PUT /api/v1/projects/{org}/{project}/packages/{format}/{name}/tags/{label}":    etiquetasDePaquete,
	"DELETE /api/v1/projects/{org}/{project}/packages/{format}/{name}/tags/{label}": func(*mundo) {}, // en etiquetasDePaquete
	"PATCH /api/v1/fragments/{key}": func(m *mundo) {
		o := m.llama(m.bot, "POST", "/api/v1/fragments", `{"visibility":"privado","files":[{"name":"a.md","content":"x"}]}`, 0)
		path := fmt.Sprintf("/api/v1/fragments/%v", o["key"])
		m.llama(m.bot, "PATCH", path, `{"visibility":"secreto"}`, 403)
		m.llama(m.bot, "PATCH", path, `{"description":"notas"}`, 0)
	},
	"DELETE /api/v1/fragments/{key}/comments/{id}": func(m *mundo) {
		o := m.llama(m.bot, "POST", "/api/v1/fragments", `{"visibility":"privado","files":[{"name":"a.md","content":"x"}]}`, 0)
		path := fmt.Sprintf("/api/v1/fragments/%v/comments", o["key"])
		c := m.llama(m.bot, "POST", path, `{"body":"una nota"}`, 0)
		m.llama(m.bot, "DELETE", fmt.Sprintf("%s/%v", path, c["id"]), "", 403)
	},
	"PUT /api/v1/orgs/{org}/new-projects": func(m *mundo) {
		const path = "/api/v1/orgs/acme/new-projects"
		m.llama(m.ana, "PUT", path, `{"visibility":"private"}`, 0)
		m.llama(m.bot, "PUT", path, `{"visibility":"public"}`, 403)
		m.llama(m.bot, "PUT", path, `{"visibility":"private"}`, 0)
	},
	"PUT /api/v1/orgs/{org}/properties/{name}": func(m *mundo) {
		if _, err := m.acc.CreateProperty(context.Background(), m.caller(m.fixture.ana), m.org,
			accounts.PropertyInput{Name: "clase", Kind: accounts.PropertyList, Options: []string{"a", "b"}, Required: true, Default: "a"}); err != nil {
			m.t.Fatal(err)
		}
		const path = "/api/v1/orgs/acme/properties/clase"
		m.llama(m.bot, "PUT", path, `{"name":"clase","type":"list","options":["a","b"],"required":false,"default":"a"}`, 403)
		m.llama(m.bot, "PUT", path, `{"name":"clase","type":"list","options":["a","b","c"],"required":true,"default":"a"}`, 0)
		m.llama(m.bot, "DELETE", path, "", 403)
	},
	"PATCH /api/v1/projects/{org}/{project}": func(m *mundo) {
		m.llama(m.ana, "POST", otroP+"/issues", `{"title":"Antes de apagar"}`, 0)
		m.llama(m.ana, "PATCH", otroP, `{"sections":{"issues":false}}`, 0)
		m.llama(m.bot, "PATCH", otroP, `{"sections":{"issues":true}}`, 403)
		m.llama(m.bot, "PATCH", otroP, `{"sections":{"wiki":false}}`, 0)
	},
	"PUT /api/v1/projects/{org}/{project}/analysis/settings":               analisisDeAgente,
	"POST /api/v1/projects/{org}/{project}/analysis/findings/{id}/dismiss": func(*mundo) {}, // en analisisDeAgente
	"POST /api/v1/projects/{org}/{project}/analysis/findings/dismiss":      func(*mundo) {}, // en analisisDeAgente
	"DELETE /api/v1/projects/{org}/{project}/analysis/reports/{id}":        func(*mundo) {}, // en analisisDeAgente
	"PUT /api/v1/projects/{org}/{project}/changes/{tx}/comments/{id}/resolved": func(m *mundo) {
		const base = proy + "/changes/1/comments"
		ajeno := m.llama(m.ana, "POST", base, `{"body":"mira esto"}`, 0)
		propio := m.llama(m.bot, "POST", base, `{"body":"mira esto otro"}`, 0)
		m.llama(m.bot, "PUT", fmt.Sprintf("%s/%v/resolved", base, ajeno["id"]), "", 403)
		m.llama(m.bot, "PUT", fmt.Sprintf("%s/%v/resolved", base, propio["id"]), "", 0)
	},
	"POST /api/v1/projects/{org}/{project}/reviews/{id}/resolve": func(m *mundo) {
		const base = proy + "/changes/2/reviews"
		ajeno := m.llama(m.ana, "POST", base, `{"state":"concern","body":"falta una prueba"}`, 0)
		propio := m.llama(m.bot, "POST", base, `{"state":"concern","body":"falta otra"}`, 0)
		m.llama(m.bot, "POST", fmt.Sprintf("%s/reviews/%v/resolve", proy, ajeno["id"]), `{"resolution":"hecho"}`, 403)
		m.llama(m.bot, "POST", fmt.Sprintf("%s/reviews/%v/resolve", proy, propio["id"]), `{}`, 0)
	},
	"POST /api/v1/projects/{org}/{project}/discussions/{number}/convert": func(m *mundo) {
		cerrada := num(m.llama(m.ana, "POST", proy+"/discussions", `{"category":"general","title":"Bloqueada","body":"texto"}`, 0))
		abierta := num(m.llama(m.ana, "POST", proy+"/discussions", `{"category":"general","title":"Abierta","body":"texto"}`, 0))
		m.exec(m.t, "UPDATE discussions SET locked = true WHERE project_id = $1 AND number = $2::int", m.pub.ID, cerrada)
		m.llama(m.bot, "POST", proy+"/discussions/"+cerrada+"/convert", `{}`, 403)
		m.llama(m.bot, "POST", proy+"/discussions/"+abierta+"/convert", `{}`, 0)
	},
	"PATCH /api/v1/projects/{org}/{project}/issues/{number}": func(m *mundo) {
		n := proy + "/issues/" + num(m.llama(m.ana, "POST", proy+"/issues", `{"title":"Uno"}`, 0))
		m.llama(m.ana, "PATCH", n, `{"locked":true}`, 0)
		m.llama(m.bot, "PATCH", n, `{"locked":false}`, 403)
		m.llama(m.bot, "PATCH", n, `{"locked":true}`, 0)
		if _, err := m.com.SetPolicy(context.Background(), m.pub, m.fixture.ana,
			community.Policy{ProposalsWho: community.WhoHumans, RequiresAcceptedIssue: true}); err != nil {
			m.t.Fatal(err)
		}
		m.llama(m.bot, "PATCH", n, `{"accepted":true}`, 403)
		m.llama(m.bot, "PATCH", n, `{"accepted":false}`, 0)
	},
	"PUT /api/v1/projects/{org}/{project}/analysis/thresholds": func(m *mundo) {
		const path = proy + "/analysis/thresholds"
		m.llama(m.bot, "PUT", path, `{"kind":"coverage","min":80}`, 0)
		m.llama(m.bot, "PUT", path, `{"kind":"coverage","min":70}`, 403)
		m.llama(m.bot, "PUT", path, `{"kind":"coverage","min":90}`, 0)
	},
	"POST /api/v1/orgs/{org}/teams/{team}/join-requests/{handle}": func(m *mundo) {
		const equipo = "/api/v1/orgs/acme/teams/revisores"
		m.llama(m.ana, "POST", "/api/v1/orgs/acme/teams", `{"slug":"revisores"}`, 0)
		m.fixture.person(m.t, "carla", "contributor")
		m.llama(m.bot, "PUT", equipo+"/members/carla", "", 0) // queda pedido
		m.llama(m.bot, "POST", equipo+"/join-requests/carla", `{"accept":true}`, 403)
		m.llama(m.bot, "POST", equipo+"/join-requests/carla", `{"accept":false}`, 0)
	},
	"PUT /api/v1/orgs/{org}/access-review/reminder": func(m *mundo) {
		const path = "/api/v1/orgs/acme/access-review/reminder"
		m.llama(m.bot, "PUT", path, `{"remind":false}`, 403)
		m.llama(m.bot, "PUT", path, `{"remind":true}`, 0)
	},
	"PUT /api/v1/projects/{org}/{project}/badges/publication": func(m *mundo) {
		const path = proy + "/badges/publication"
		m.llama(m.bot, "PUT", path, `{"badge":"verde","published":true}`, 403)
		m.llama(m.bot, "PUT", path, `{"badge":"verde","published":false}`, 0)
	},
	"POST /api/v1/projects/{org}/{project}/environments/{name}/unlock": func(m *mundo) {
		if _, _, err := m.dep.SaveEnvironment(context.Background(), m.pub, whoOf(m.fixture.ana), deployments.EnvironmentInput{Name: "pruebas", Position: 1}); err != nil {
			m.t.Fatal(err)
		}
		const env = proy + "/environments/pruebas"
		m.llama(m.ana, "POST", env+"/lock", `{"reason":"arreglando"}`, 0)
		m.llama(m.bot, "POST", env+"/unlock", `{}`, 403)
		m.llama(m.ana, "POST", env+"/unlock", `{}`, 0)
		m.llama(m.bot, "POST", env+"/lock", `{"reason":"mirando"}`, 0)
		m.llama(m.bot, "POST", env+"/unlock", `{}`, 0)
	},
	"DELETE /api/v1/projects/{org}/{project}/webhooks/{id}": func(m *mundo) {
		h := m.llama(m.ana, "POST", proy+"/webhooks", `{"name":"chat","url":"https://ejemplo.com/h"}`, 0)
		m.llama(m.bot, "DELETE", fmt.Sprintf("%s/webhooks/%v", proy, h["id"]), "", 403)
	},
	"DELETE /api/v1/orgs/{org}/webhooks/{id}": func(m *mundo) {
		h := m.llama(m.ana, "POST", "/api/v1/orgs/acme/webhooks", `{"name":"chat","url":"https://ejemplo.com/h"}`, 0)
		m.llama(m.bot, "DELETE", fmt.Sprintf("/api/v1/orgs/acme/webhooks/%v", h["id"]), "", 403)
	},
	"DELETE /api/v1/orgs/{org}/teams/{team}": func(m *mundo) {
		m.llama(m.ana, "POST", "/api/v1/orgs/acme/teams", `{"slug":"revisores"}`, 0)
		m.llama(m.bot, "DELETE", "/api/v1/orgs/acme/teams/revisores", "", 403)
	},
	"DELETE /api/v1/orgs/{org}/boards/{number}/status-updates/{id}": func(m *mundo) {
		m.llama(m.ana, "POST", "/api/v1/orgs/acme/boards", `{"title":"Plan"}`, 0)
		m.llama(m.bot, "DELETE", "/api/v1/orgs/acme/boards/1/status-updates/"+uuid.NewString(), "", 403)
	},
	"DELETE /api/v1/orgs/{org}/boards/{number}/removed/{id}": func(m *mundo) {
		const tablero = "/api/v1/orgs/acme/boards"
		m.llama(m.ana, "POST", tablero, `{"title":"Plan"}`, 0)
		item := m.llama(m.ana, "POST", tablero+"/1/items", `{"draft":{"title":"Notas"}}`, 0)
		m.llama(m.bot, "DELETE", fmt.Sprintf("%s/1/items/%v", tablero, item["id"]), "", 0)
		m.purga(tablero + "/1/removed")
	},
	"DELETE /api/v1/projects/{org}/{project}/removed/{id}": func(m *mundo) {
		m.llama(m.ana, "POST", proy+"/labels", `{"name":"fallo","color":"ff0000"}`, 0)
		m.llama(m.bot, "DELETE", proy+"/labels/fallo", "", 0)
		m.purga(proy + "/removed")
	},
	"DELETE /api/v1/orgs/{org}/removed/{id}": func(m *mundo) {
		m.llama(m.ana, "POST", "/api/v1/orgs/acme/issue-types", `{"name":"Deuda","color":"6b7280"}`, 0)
		m.llama(m.bot, "DELETE", "/api/v1/orgs/acme/issue-types/Deuda?confirm=true", "", 0)
		m.purga("/api/v1/orgs/acme/removed")
	},
	"PATCH /api/v1/projects/{org}/{project}/discussions/{number}/poll": func(m *mundo) {
		n := num(m.llama(m.ana, "POST", proy+"/discussions", `{"category":"encuestas","title":"Elegir","body":"texto","poll_options":["Sí","No"]}`, 0))
		m.llama(m.bot, "PATCH", fmt.Sprintf("%s/discussions/%v/poll", proy, n), `{"closed":true}`, 403)
	},
	"PUT /api/v1/projects/{org}/{project}/watch": func(m *mundo) {
		m.llama(m.bot, "PUT", proy+"/watch", `{"level":"todo"}`, 403)
	},
	"DELETE /api/v1/collections/{slug}": func(m *mundo) {
		if _, err := m.pool.Exec(context.Background(), `UPDATE projects SET visibility = 'public', listed = true WHERE id = $1`, m.pub.ID); err != nil {
			m.t.Fatal(err)
		}
		m.llama(m.ana, "POST", "/api/v1/collections", `{"org":"acme","title":"Herramientas","slug":"herramientas","projects":["acme/abierto"]}`, 0)
		m.llama(m.bot, "DELETE", "/api/v1/collections/herramientas", "", 403)
	},
	"PUT /api/v1/projects/{org}/{project}/proposals/settings": func(m *mundo) {
		const path = proy + "/proposals/settings"
		m.llama(m.ana, "PUT", path, `{"review_required":true,"require_resolved":true}`, 0)
		m.llama(m.bot, "PUT", path, `{"require_resolved":false}`, 403)
		m.llama(m.bot, "PUT", path, `{"review_required":false}`, 403)
		m.llama(m.bot, "PUT", path, `{"require_resolved":true}`, 0)
	},
	"PUT /api/v1/projects/{org}/{project}/proposals/{number}/comments/{id}/resolved": func(m *mundo) {
		base := m.propuesta()
		ajeno := m.llama(m.ana, "POST", base+"/comments", `{"body":"mira esto"}`, 0)
		propio := m.llama(m.bot, "POST", base+"/comments", `{"body":"mira esto otro"}`, 0)
		m.llama(m.bot, "PUT", fmt.Sprintf("%s/comments/%v/resolved", base, ajeno["id"]), "", 403)
		m.llama(m.bot, "PUT", fmt.Sprintf("%s/comments/%v/resolved", base, propio["id"]), "", 0)
	},
	"DELETE /api/v1/projects/{org}/{project}/proposals/{number}/reviewers/{user}": func(m *mundo) {
		base := m.propuesta()
		m.llama(m.ana, "POST", base+"/reviewers", `{"user":"ana"}`, 0)
		m.llama(m.bot, "DELETE", base+"/reviewers/ana", "", 403)
	},
	"DELETE /api/v1/projects/{org}/{project}/proposals/{number}/dependencies/{on}": func(m *mundo) {
		base := m.propuesta()
		m.propuesta()
		m.propuesta()
		beto := m.token(m.t, m.beto, m.beto, authz.ProjectRead, authz.ProjectComment)
		// La que puso quien propone, sin permiso de unir, y luego la que además puso quien puede unir.
		m.llama(beto, "PUT", base+"/dependencies/2", "", 0)
		m.llama(m.bot, "DELETE", base+"/dependencies/2", "", 403)
		m.llama(m.ana, "PUT", base+"/dependencies/2", "", 0)
		m.llama(m.bot, "PUT", base+"/dependencies/2", "", 0) // repetirla no la hace suya
		m.llama(m.bot, "DELETE", base+"/dependencies/2", "", 403)
		m.llama(m.bot, "PUT", base+"/dependencies/3", "", 0)
		m.llama(m.bot, "DELETE", base+"/dependencies/3", "", 0)
	},
	"PUT /api/v1/projects/{org}/{project}/protected-markers": func(m *mundo) {
		const path = proy + "/protected-markers"
		m.llama(m.bot, "PUT", path, `{"patterns":["v*"]}`, 0)
		m.llama(m.bot, "PUT", path, `{"patterns":[]}`, 403)
	},
	"PUT /api/v1/projects/{org}/{project}/site": func(m *mundo) {
		const path = proy + "/site"
		m.llama(m.bot, "PUT", path, `{"publish":"verde"}`, 0)
		m.llama(m.bot, "PUT", path, `{"publish":"tronco"}`, 403)
		m.llama(m.bot, "DELETE", path, "", 0)
		m.llama(m.bot, "PUT", path, `{"publish":"tronco"}`, 403)
		m.llama(m.bot, "PUT", path, `{"folder":"docs"}`, 0)
	},
	"POST /api/v1/projects/{org}/{project}/token-usage": func(m *mundo) {
		body := func(n int) string {
			return fmt.Sprintf(`{"entries":[{"key":"k1","day":"2026-12-01","model":"m","input_tokens":%d}]}`, n)
		}
		m.llama(m.bot, "POST", proy+"/token-usage", body(10), 0)
		m.llama(m.bot, "POST", proy+"/token-usage", body(1), 403)
		m.llama(m.bot, "POST", proy+"/token-usage", body(11), 0)
		m.llama(m.bot, "DELETE", proy+"/token-usage", "", 403)
	},
	"PATCH /api/v1/projects/{org}/{project}/trunk-settings": func(m *mundo) {
		const path = proy + "/trunk-settings"
		m.llama(m.ana, "PATCH", path, `{"per_owner":3}`, 0)
		m.llama(m.bot, "PATCH", path, `{"per_owner":4}`, 403)
		m.llama(m.bot, "PATCH", path, `{"per_owner":2}`, 0)
	},
	"PUT /api/v1/projects/{org}/{project}/wiki/settings": func(m *mundo) {
		const path = proy + "/wiki/settings"
		m.llama(m.bot, "PUT", path, `{"maintainers_only":true}`, 0)
		m.llama(m.bot, "PUT", path, `{"maintainers_only":false}`, 403)
	},
}

func analisisDeAgente(m *mundo) {
	const settings = proy + "/analysis/settings"
	m.llama(m.ana, "PUT", settings, `{"gate_severity":"medium"}`, 0)
	m.llama(m.bot, "POST", proy+"/changes/1/analysis/sarif", sarifOne, 0)
	m.llama(m.bot, "PUT", settings, `{}`, 403)
	m.llama(m.bot, "PUT", settings, `{"gate_severity":"low"}`, 0)
	_, _, found := m.send("GET", proy+"/analysis/findings?tx=1", m.bot, "")
	_, _, reports := m.send("GET", proy+"/analysis/reports?tx=1", m.bot, "")
	if len(found) == 0 || len(reports) == 0 {
		m.t.Fatalf("análisis sin hallazgos o sin informes: %v %v", found, reports)
	}
	m.llama(m.bot, "POST", fmt.Sprintf("%s/analysis/findings/%v/dismiss", proy, found[0].(map[string]any)["id"]), `{"reason":"estorba"}`, 403)
	m.llama(m.bot, "DELETE", fmt.Sprintf("%s/analysis/reports/%v", proy, reports[0].(map[string]any)["id"]), "", 403)
	m.llama(m.bot, "POST", proy+"/analysis/findings/dismiss", fmt.Sprintf(`{"ids":["%v"],"reason":"estorba"}`, found[0].(map[string]any)["id"]), 403)
}

// propuesta abre una de beto, distinta cada vez, y devuelve su dirección.
func (m *mundo) propuesta() string {
	m.t.Helper()
	beto := m.token(m.t, m.beto, m.beto, authz.ProjectRead, authz.ProjectPropose)
	m.abiertas++
	o := m.llama(beto, "POST", proy+"/proposals", fmt.Sprintf(`{"title":"Una guía %d","files":[{"path":"docs/guia.md","content":"x\n"}]}`, m.abiertas), 0)
	return proy + "/proposals/" + num(o)
}

// El agente mantenedor, con todos los permisos que se pueden marcar y quien responde por él dueña de la organización, hace de
// verdad cada llamada de persona o de solo endurecer.
func TestAgenteConTodoNoAfloja(t *testing.T) {
	for _, route := range slices.Sorted(maps.Keys(api.AgentClasses)) {
		class := api.AgentClasses[route]
		if class != api.AgentHarden && class != api.AgentNever {
			continue
		}
		t.Run(route, func(t *testing.T) {
			if why, later := pendientesDeAgente[route]; later {
				t.Skipf("pendiente de %s", why)
			}
			m := nuevoMundo(t)
			if call, ready := llamadasDeAgente[route]; ready {
				call(m)
				return
			}
			if class == api.AgentHarden {
				t.Fatalf("solo endurece y sin su llamada: añádela a llamadasDeAgente con lo que afloja (403) y lo que aprieta (pasa)")
			}
			method, path, _ := strings.Cut(route, " ")
			m.llama(m.bot, method, rellena(path), `{}`, 403)
		})
	}
}
