package api_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

const emptyURL = "/api/v1/orgs/acme/projects/empty"

type emptyEnv struct {
	*fixture
	jd  *jigdtest.Server
	onb *onboarding.Service
}

// setupEmpty es setup con un jigd real y el servicio que crea proyectos, como lo conecta la web.
func setupEmpty(t *testing.T) *emptyEnv {
	t.Helper()
	jd := jigdtest.Start(t)
	f := setup(t)
	svc, err := onboarding.New(f.pool, jigd.New(jd.Socket), authz.New(f.q), make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	svc.Remote = "https://jig.example.com"
	f.a.SetTemplates(svc)
	return &emptyEnv{fixture: f, jd: jd, onb: svc}
}

func (e *emptyEnv) post(path, token, body string) (int, map[string]any) {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.RemoteAddr = "198.51.100.3:5555"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	var obj map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &obj)
	return w.Code, obj
}

func (e *emptyEnv) role(t *testing.T, u store.User, role string) {
	t.Helper()
	if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func (e *emptyEnv) count(t *testing.T, query string, args ...any) (n int) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

var createPerms = []authz.Action{authz.ProjectCreate, authz.ProjectRead, authz.ProjectLand}

// La sesión de «jh» con lo que sale marcado no lleva project.create: «jh subir» a su propio espacio contestaba «No existe esa
// organización». Ahora dice qué falta, lo mismo exista la organización o no.
func TestCrearSinElPermisoDiceCualFalta(t *testing.T) {
	e := setupEmpty(t)
	e.role(t, e.ana, "maintainer")
	tok := e.token(t, e.ana, e.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose)
	var vistos []string
	for _, path := range []string{emptyURL, "/api/v1/orgs/no-existe/projects/empty"} {
		code, obj := e.post(path, tok, `{"slug":"nuevo"}`)
		body, _ := obj["error"].(map[string]any)
		msg, _ := body["message"].(string)
		if code != 403 || errCode(obj) != "forbidden" || !strings.Contains(msg, "(project.create)") {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		vistos = append(vistos, msg)
	}
	if vistos[0] != vistos[1] {
		t.Errorf("la respuesta cuenta si la organización existe: %q / %q", vistos[0], vistos[1])
	}
}

func TestAgenteNoCreaDondeSuResponsableNoPuedeNiGanaOtroAcceso(t *testing.T) {
	e := setupEmpty(t)
	ctx := context.Background()
	bot := e.token(t, e.bot, e.ana, createPerms...)

	// Ana es contribuidora: ni ella ni su agente crean.
	for _, tok := range []string{bot, e.token(t, e.ana, e.ana, createPerms...)} {
		if code, obj := e.post(emptyURL, tok, `{"slug":"nuevo"}`); code != 403 && code != 404 {
			t.Fatalf("crear sin poder el responsable: %d %v", code, obj)
		}
	}
	if n := e.count(t, "SELECT count(*) FROM projects WHERE slug = 'nuevo'"); n != 0 {
		t.Fatalf("quedó %d proyecto", n)
	}

	e.role(t, e.ana, "maintainer")
	// Un token que no lo concede aparte no crea, ni con el de crear de antes; uno limitado a proyectos, tampoco.
	old := e.token(t, e.bot, e.ana, authz.OrgProjectCreate, authz.OrgRead, authz.ProjectRead, authz.ProjectLand)
	limited, _, err := e.tok.Create(ctx, e.caller(e.ana), tokens.CreateInput{Owner: e.bot, Name: "t", Permissions: createPerms, ProjectIDs: []uuid.UUID{e.priv.ID}})
	if err != nil {
		t.Fatal(err)
	}
	for name, tok := range map[string]string{"sin project.create": old, "limitado a un proyecto": limited} {
		if code, obj := e.post(emptyURL, tok, `{"slug":"nuevo"}`); code != 403 && code != 404 {
			t.Fatalf("%s: %d %v", name, code, obj)
		}
	}
	if code, obj := e.post(emptyURL, bot, `{"slug":"nuevo","visibility":"public"}`); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("publicar con un token: %d %v", code, obj)
	}
	// En una organización donde su responsable no está, no existe.
	other, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if code, obj := e.post("/api/v1/orgs/"+other.Slug+"/projects/empty", bot, `{"slug":"nuevo"}`); code != 404 {
		t.Fatalf("organización ajena: %d %v", code, obj)
	}

	code, obj := e.post(emptyURL, bot, `{"slug":"nuevo"}`)
	if code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	p := obj["project"].(map[string]any)
	if p["visibility"] != "private" || obj["upload_command"] != "jig push https://jig.example.com "+p["jig_project"].(string)+" --dry-run" ||
		!strings.Contains(obj["upload_note"].(string), "jig --server https://jig.example.com git upload . --project "+p["jig_project"].(string)) {
		t.Fatalf("respuesta: %v", obj)
	}
	// La responsable queda de dueña, el agente de contribuidor de ese proyecto, y no entra en la organización.
	for _, want := range []struct {
		u    store.User
		role string
	}{{e.ana, "owner"}, {e.bot, "contributor"}} {
		if n := e.count(t, "SELECT count(*) FROM project_roles r JOIN projects p ON p.id = r.project_id WHERE p.slug = 'nuevo' AND r.user_id = $1 AND r.role = $2", want.u.ID, want.role); n != 1 {
			t.Errorf("rol %s de %s: %d", want.role, want.u.Handle, n)
		}
	}
	if n := e.count(t, "SELECT count(*) FROM project_roles WHERE user_id = $1", e.bot.ID); n != 1 {
		t.Errorf("el agente tiene %d roles", n)
	}
	if n := e.count(t, "SELECT count(*) FROM org_members WHERE user_id = $1", e.bot.ID); n != 0 {
		t.Error("el agente entró en la organización")
	}
	if code, _, _, _ := e.get("/api/v1/projects/acme/cerrado", bot); code != 404 {
		t.Errorf("el agente lee otro privado de su responsable: %d", code)
	}
	if n := e.count(t, "SELECT count(*) FROM audit_events WHERE action = 'project.created' AND resource_id = 'acme/nuevo'"); n != 1 {
		t.Errorf("auditoría: %d", n)
	}
	// Con ese token, jigd le deja leer y entrar en lo que creó, y en nada más.
	if got := e.jigdScopes(t, bot); !slices.Equal(got, []string{"project:nuevo:land", "project:nuevo:read"}) {
		t.Errorf("alcances hacia jigd: %v", got)
	}
}

// jigdScopes es lo que lleva el token hacia jigd que se saca con raw, en orden.
func (e *emptyEnv) jigdScopes(t *testing.T, raw string) []string {
	t.Helper()
	ctx := context.Background()
	keys, err := tokens.NewKeyring(ctx, e.q, func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }())
	if err != nil {
		t.Fatal(err)
	}
	ex := tokens.NewExchanger(e.tok, keys, authz.New(e.q), e.q, "https://hub.example.com", []string{"https://jig.example.com"})
	res, refused := ex.Exchange(ctx, tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: raw, Audience: "https://jig.example.com", IP: "198.51.100.8"})
	if refused != nil {
		t.Fatal(refused)
	}
	out := strings.Fields(res.Scope)
	slices.Sort(out)
	return out
}

func TestCrearVacioNoRevelaNombresYCuentaEnElCupoDelResponsable(t *testing.T) {
	e := setupEmpty(t)
	// A quien no puede crear se le contesta lo mismo exista o no el nombre.
	member := e.token(t, e.beto, e.beto, append([]authz.Action{authz.OrgRead}, createPerms...)...)
	c1, taken := e.post(emptyURL, member, `{"slug":"cerrado"}`)
	c2, free := e.post(emptyURL, member, `{"slug":"no-hay"}`)
	msg := func(o map[string]any) any { return o["error"].(map[string]any)["message"] }
	if c1 != 403 || c2 != 403 || msg(taken) != msg(free) {
		t.Fatalf("revela el nombre: %d %v / %d %v", c1, taken, c2, free)
	}

	e.role(t, e.ana, "maintainer")
	bot, ana := e.token(t, e.bot, e.ana, createPerms...), e.token(t, e.ana, e.ana, createPerms...)
	if code, obj := e.post(emptyURL, bot, `{"slug":"no vale"}`); code != 400 {
		t.Fatalf("nombre no válido: %d %v", code, obj)
	}
	e.onb.Daily = &accounts.DailyLimit{Pool: e.pool, PerDay: 1}
	if code, obj := e.post(emptyURL, bot, `{"slug":"uno","visibility":"internal"}`); code != 201 || obj["project"].(map[string]any)["visibility"] != "internal" {
		t.Fatalf("primero: %d %v", code, obj)
	}
	for name, tok := range map[string]string{"el agente": bot, "su responsable": ana} {
		if code, obj := e.post(emptyURL, tok, `{"slug":"dos"}`); code != http.StatusTooManyRequests {
			t.Errorf("%s pasa del cupo: %d %v", name, code, obj)
		}
	}
}

func TestCrearConLenguajeNaceConArchivos(t *testing.T) {
	e := setupEmpty(t)
	e.role(t, e.ana, "maintainer")
	tok := e.token(t, e.ana, e.ana, createPerms...)
	for _, body := range []string{`{"slug":"mal","language":"cobol"}`, `{"slug":"mal","language":"vacio"}`, `{"slug":"mal","license":"gpl"}`} {
		if code, obj := e.post(emptyURL, tok, body); code != 422 || errCode(obj) != "invalid" {
			t.Fatalf("%s: %d %v", body, code, obj)
		}
	}
	code, obj := e.post(emptyURL, tok, `{"slug":"congo","language":"go","license":"mit"}`)
	if code != 201 || obj["upload_command"] != nil || obj["upload_note"] == "" {
		t.Fatalf("con lenguaje: %d %v", code, obj)
	}
}
