package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type mutFixture struct {
	*fixture
	olga store.User // dueña de la organización
	mara store.User // mantenedora de la organización
	out  store.User // de fuera
}

// withAccounts arma el fixture con la API conectada a internal/accounts y un jigd falso que conoce los proyectos de jig de la prueba.
func withAccounts(t *testing.T) *mutFixture {
	t.Helper()
	ctx := context.Background()
	f := setup(t)
	f.a = api.New(api.Deps{Q: f.q, Authz: authz.New(f.q), Tokens: f.tok, BaseURL: "https://hub.example.com", Accounts: f.acc})
	f.a.SetTools(api.Tools{JD: fakeJigd(t, func(op string, args map[string]any) (any, string) {
		if op == "projects" {
			return map[string]any{"projects": []string{"abierto", "cerrado", "nuevo", "otro", "tercero"}}, ""
		}
		return nil, "InvalidArgument"
	})})
	f.h = f.a
	m := &mutFixture{fixture: f}
	mk := func(h string, role string) store.User {
		u, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: strings.ToUpper(h)})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: role}); err != nil {
				t.Fatal(err)
			}
		}
		return u
	}
	m.olga, m.mara, m.out = mk("olga", "owner"), mk("mara", "maintainer"), mk("fuera", "")
	return m
}

func (m *mutFixture) project(t *testing.T, slug string) store.Project {
	t.Helper()
	p, err := m.q.GetProject(context.Background(), store.GetProjectParams{OrgID: m.org.ID, Slug: slug})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (m *mutFixture) audited(t *testing.T, action, resource string) bool {
	t.Helper()
	rows := dbtest.Auditoria(t, m.q, &m.org.ID, nil)
	for _, r := range rows {
		if r.Action == action && r.ResourceID == resource {
			return true
		}
	}
	return false
}

func TestCrearProyectoPorAPI(t *testing.T) {
	m := withAccounts(t)
	const url = "/api/v1/orgs/acme/projects"
	create := authz.OrgProjectCreate
	tMara := m.token(t, m.mara, m.mara, create, authz.OrgRead)

	if code, _, _ := m.send("POST", url, "", `{"slug":"nuevo"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	// Un token sin org.project.create no crea, aunque su titular pueda; uno con el permiso pero titular lector o contribuidor tampoco.
	if code, obj, _ := m.send("POST", url, m.token(t, m.mara, m.mara, authz.OrgRead), `{"slug":"nuevo"}`); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("token sin el permiso: %d %v", code, obj)
	}
	if code, obj, _ := m.send("POST", url, m.token(t, m.beto, m.beto, create, authz.OrgRead), `{"slug":"nuevo"}`); code != 403 {
		t.Fatalf("contribuidor con el permiso en el token: %d %v", code, obj)
	}
	// Quien no es de la organización ni la ve: 404 como si no existiera.
	if code, _, _ := m.send("POST", url, m.token(t, m.out, m.out, create), `{"slug":"nuevo"}`); code != 404 {
		t.Fatalf("persona de fuera: %d", code)
	}
	if code, obj, _ := m.send("POST", "/api/v1/orgs/nada/projects", tMara, `{"slug":"nuevo"}`); code != 404 || !strings.Contains(obj["error"].(map[string]any)["message"].(string), "list_organizations") {
		t.Fatalf("organización inexistente: %d %v", code, obj)
	}
	// Un token limitado a un proyecto no crea proyectos nuevos.
	scoped, _, err := m.tok.Create(context.Background(), m.caller(m.mara), tokensIn(m.mara, m.pub.ID, create))
	if err != nil {
		t.Fatal(err)
	}
	if code, _, _ := m.send("POST", url, scoped, `{"slug":"nuevo"}`); code != 404 { // el alcance por proyecto tampoco deja ver la organización
		t.Fatalf("token de un solo proyecto: %d", code)
	}
	// La visibilidad no se fija por la API: ni pública ni nada.
	for _, body := range []string{`{"slug":"otro","visibility":"public"}`, `{"slug":"otro","visibility":"private"}`} {
		if code, obj, _ := m.send("POST", url, tMara, body); code != 400 || errCode(obj) != "invalid_request" {
			t.Fatalf("visibilidad en el cuerpo %s: %d %v", body, code, obj)
		}
	}
	// Ataque: ni la mantenedora ni la dueña registran un nombre de jig, exista o no, sea cual sea su modo de instalación.
	for _, tok := range []string{tMara, m.token(t, m.olga, m.olga, create)} {
		for _, body := range []string{`{"slug":"tercero"}`, `{"slug":"mio","jig_project":"tercero"}`, `{"slug":"fantasma"}`} {
			code, obj, _ := m.send("POST", url, tok, body)
			if code != 403 {
				t.Fatalf("sin administrar la instalación: %d %v", code, obj)
			}
			msg := obj["error"].(map[string]any)["message"].(string)
			if !strings.Contains(msg, "administrador") || !strings.Contains(msg, "create_project") || !strings.Contains(msg, "/projects/empty") {
				t.Fatalf("el «no» no dice cómo crear uno vacío: %q", msg)
			}
		}
	}
	if err := m.q.SetInstanceAdmin(context.Background(), store.SetInstanceAdminParams{ID: m.mara.ID, IsInstanceAdmin: true}); err != nil {
		t.Fatal(err)
	}
	m.mara.IsInstanceAdmin = true
	unmarked := m.token(t, m.mara, m.mara, create, authz.OrgRead)
	if code, obj, _ := m.send("POST", url, unmarked, `{"slug":"fantasma"}`); code != 403 || !strings.Contains(obj["error"].(map[string]any)["message"].(string), "Administrar la instalación") {
		t.Fatalf("administrador con un token sin la casilla: %d %v", code, obj)
	}
	tMara = m.token(t, m.mara, m.mara, create, authz.OrgRead, authz.InstanceManage)
	if code, obj, _ := m.send("POST", url, tMara, `{"slug":"fantasma"}`); code != 400 || !strings.Contains(obj["error"].(map[string]any)["message"].(string), "jigd") {
		t.Fatalf("proyecto de jig inexistente: %d %v", code, obj)
	}
	if code, _, _ := m.send("POST", url, tMara, `{"slug":"Nombre Malo","jig_project":"otro"}`); code != 400 {
		t.Fatalf("nombre corto inválido: %d", code)
	}
	for _, slug := range []string{"nuevo", "otro", "fantasma"} {
		if _, err := m.q.GetProject(context.Background(), store.GetProjectParams{OrgID: m.org.ID, Slug: slug}); err == nil {
			t.Fatalf("%s no debía crearse todavía", slug)
		}
	}

	code, obj, _ := m.send("POST", url, tMara, `{"slug":"nuevo","name":"Nuevo","description":"  hecho por API "}`)
	if code != 201 || obj["visibility"] != "private" || obj["slug"] != "nuevo" || obj["jig_project"] != "nuevo" || obj["description"] != "hecho por API" || obj["role"] != "owner" {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if !m.audited(t, "project.created", "acme/nuevo") {
		t.Fatal("falta el evento project.created en la auditoría")
	}
	if code, obj, _ := m.send("POST", url, tMara, `{"slug":"nuevo"}`); code != 409 || errCode(obj) != "conflict" {
		t.Fatalf("repetido: %d %v", code, obj)
	}
	// El proyecto nuevo es privado: otro miembro de la organización no lo ve.
	if code, _, _, _ := m.get("/api/v1/projects/acme/nuevo", m.token(t, m.beto, m.beto, authz.ProjectRead)); code != 404 {
		t.Fatalf("el nuevo es privado: %d", code)
	}
	// Con jig_project distinto del nombre corto.
	if code, obj, _ := m.send("POST", url, tMara, `{"slug":"alias","jig_project":"otro"}`); code != 201 || obj["jig_project"] != "otro" {
		t.Fatalf("jig_project aparte: %d %v", code, obj)
	}
}

func TestCambiarProyectoPorAPI(t *testing.T) {
	m := withAccounts(t)
	const url = "/api/v1/projects/acme/cerrado"
	settings := authz.ProjectSettings
	tAna := m.token(t, m.ana, m.ana, settings, authz.ProjectRead) // mantenedora del privado

	if code, _, _ := m.send("PATCH", url, "", `{"name":"X"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _ := m.send("PATCH", url, m.token(t, m.ana, m.ana, authz.ProjectRead), `{"name":"X"}`); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("token sin project.settings: %d %v", code, obj)
	}
	// Quien no lee el proyecto recibe 404; quien lo lee sin rol de mantenedor, 403 aunque el token traiga el permiso.
	if code, _, _ := m.send("PATCH", url, m.token(t, m.beto, m.beto, settings, authz.ProjectRead), `{"name":"X"}`); code != 404 {
		t.Fatalf("sin acceso al privado: %d", code)
	}
	if code, _, _ := m.send("PATCH", "/api/v1/projects/acme/abierto", m.token(t, m.beto, m.beto, settings, authz.ProjectRead), `{"name":"X"}`); code != 403 {
		t.Fatalf("contribuidor en un público: %d", code)
	}
	if code, _, _ := m.send("PATCH", "/api/v1/projects/acme/abierto", "", `{"name":"X"}`); code != 401 {
		t.Fatalf("anónimo en un público: %d", code)
	}
	// Ni la visibilidad ni otros campos entran por aquí.
	for _, body := range []string{`{"visibility":"public"}`, `{"slug":"otro"}`, `{"name":""}`, `{"name":"   "}`, `no es json`} {
		if code, obj, _ := m.send("PATCH", url, tAna, body); code != 400 || errCode(obj) != "invalid_request" {
			t.Fatalf("cuerpo %q: %d %v", body, code, obj)
		}
	}
	if m.project(t, "cerrado").Visibility != "private" || m.project(t, "cerrado").Name != "Cerrado" {
		t.Fatal("un cuerpo rechazado no debe cambiar nada")
	}

	code, obj, _ := m.send("PATCH", url, tAna, `{"description":"el cerrado"}`)
	if code != 200 || obj["name"] != "Cerrado" || obj["description"] != "el cerrado" {
		t.Fatalf("solo la descripción: %d %v", code, obj)
	}
	code, obj, _ = m.send("PATCH", url, tAna, `{"name":"Cerrado 2"}`)
	if code != 200 || obj["name"] != "Cerrado 2" || obj["description"] != "el cerrado" || obj["visibility"] != "private" {
		t.Fatalf("solo el nombre: %d %v", code, obj)
	}
	if p := m.project(t, "cerrado"); p.Name != "Cerrado 2" || p.Slug != "cerrado" {
		t.Fatalf("en la base: %+v", p)
	}
	if !m.audited(t, "project.updated", "cerrado") {
		t.Fatal("falta el evento project.updated en la auditoría")
	}
}

func TestAccesosDelProyectoPorAPI(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	team, err := m.q.CreateTeam(ctx, store.CreateTeamParams{OrgID: m.org.ID, Slug: "core", Name: "Core"})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.SetProjectTeamRole(ctx, store.SetProjectTeamRoleParams{OrgID: m.org.ID, ProjectID: m.priv.ID, TeamID: &team.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	if err := m.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: m.org.ID, ProjectID: m.priv.ID, UserID: &m.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	const url = "/api/v1/projects/acme/cerrado/access"
	tAna := m.token(t, m.ana, m.ana, authz.ProjectSettings, authz.ProjectRead)

	if code, _, _, _ := m.get(url, ""); code != 401 {
		t.Fatalf("sin token: %d", code)
	}
	if code, obj, _, _ := m.get(url, m.token(t, m.ana, m.ana, authz.ProjectRead)); code != 403 || errCode(obj) != "forbidden" {
		t.Fatalf("token sin project.settings: %d %v", code, obj)
	}
	if code, _, _, _ := m.get(url, m.token(t, m.beto, m.beto, authz.ProjectSettings, authz.ProjectRead)); code != 404 {
		t.Fatalf("sin acceso al privado: %d", code)
	}
	if code, _, _, _ := m.get("/api/v1/projects/acme/abierto/access", m.token(t, m.beto, m.beto, authz.ProjectSettings, authz.ProjectRead)); code != 403 {
		t.Fatalf("contribuidor: %d", code)
	}
	code, _, arr, _ := m.get(url, tAna)
	if code != 200 || len(arr) != 3 {
		t.Fatalf("lista de accesos: %d %v", code, arr)
	}
	got := map[string]string{}
	for _, v := range arr {
		j := v.(map[string]any)
		ak, _ := j["account_kind"].(string)
		got[j["kind"].(string)+":"+j["handle"].(string)] = j["role"].(string) + "/" + ak
	}
	if got["user:ana"] != "maintainer/person" || got["user:claude-ana"] != "contributor/agent" || got["team:core"] != "reader/" {
		t.Fatalf("accesos: %v", got)
	}
	// Se pagina como las demás listas.
	_, obj, page, _ := m.get(url+"?limit=2", tAna)
	if len(page) != 2 || obj["next_cursor"] == nil {
		t.Fatalf("página: %v %v", page, obj)
	}
}

// Lo que decide permisos no tiene ruta en la API ni cabe en un token, ni siquiera el de la dueña de la organización.
func TestPermisosNoSeOfrecenPorAPI(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	grantable := authz.TokenGrantable
	owner := m.token(t, m.olga, m.olga, grantable...)

	// No hay forma de pedir un token con esas acciones.
	for _, act := range []authz.Action{authz.ProjectAccess, authz.ProjectDelete, authz.OrgMembersManage, authz.OrgTeamsManage, authz.OrgSettings} {
		if authz.IsTokenGrantable(act) {
			t.Errorf("%s no puede ir en un token", act)
		}
		if _, _, err := m.tok.Create(ctx, m.caller(m.olga), tokensIn(m.olga, uuidNil, act)); err == nil {
			t.Errorf("se creó un token con %s", act)
		}
	}

	// La dueña con sesión sí decide; con un token que lleva todo lo que un token puede llevar, no.
	session := authz.ActorOf(m.olga)
	scope := authz.TokenScope{Permissions: map[authz.Action]bool{}}
	for _, g := range grantable {
		scope.Permissions[g] = true
	}
	viaToken := session.WithToken(scope)
	az := authz.New(m.q)
	res := authz.ProjectRes(m.priv)
	for _, act := range []authz.Action{authz.ProjectAccess, authz.ProjectVisibility, authz.ProjectDelete} {
		if !az.Can(ctx, session, act, res) {
			t.Errorf("la dueña con sesión debe poder %s", act)
		}
		if az.Can(ctx, viaToken, act, res) {
			t.Errorf("un token no puede %s", act)
		}
	}
	if !az.Can(ctx, session, authz.OrgMembersManage, authz.OrgRes(m.org.ID)) || az.Can(ctx, viaToken, authz.OrgMembersManage, authz.OrgRes(m.org.ID)) {
		t.Error("org.members.manage es de la sesión de una persona")
	}
	// El servicio de cuentas también lo niega (403) con ese actor, y no cambia nada.
	caller := m.caller(m.olga)
	caller.Actor = viaToken
	if _, err := m.acc.SetVisibility(ctx, caller, m.priv, authz.VisPublic); err == nil {
		t.Error("SetVisibility con token debía fallar")
	}
	if err := m.acc.SetProjectUserRole(ctx, caller, m.priv, "beto", authz.RoleOwner); err == nil {
		t.Error("SetProjectUserRole con token debía fallar")
	}
	if m.project(t, "cerrado").Visibility != "private" {
		t.Fatal("la visibilidad cambió")
	}

	// Y por HTTP, con el token de la dueña con todos los permisos posibles, ninguna de esas rutas existe.
	for _, c := range []struct{ method, path, body string }{
		{"PUT", "/api/v1/projects/acme/cerrado/access/beto", `{"role":"owner"}`},
		{"POST", "/api/v1/projects/acme/cerrado/access", `{"user":"beto","role":"owner"}`},
		{"DELETE", "/api/v1/projects/acme/cerrado/access/ana", ``},
		{"POST", "/api/v1/projects/acme/cerrado/visibility", `{"visibility":"public"}`},
		{"DELETE", "/api/v1/projects/acme/cerrado", ``},
		{"POST", "/api/v1/orgs/acme/members", `{"user":"fuera","role":"owner"}`},
		{"PUT", "/api/v1/orgs/acme/members/fuera", `{"role":"owner"}`},
		{"DELETE", "/api/v1/orgs/acme/members/beto", ``},
		{"PATCH", "/api/v1/orgs/acme", `{"name":"Otra"}`},
	} {
		if code, _, _ := m.send(c.method, c.path, owner, c.body); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
			t.Errorf("%s %s con token de dueña: %d (no debe existir)", c.method, c.path, code)
		}
	}
	// La visibilidad sí tiene ruta, para un token que la lleve marcada («jh»); sin la marca, no.
	if code, _, _ := m.send("PUT", "/api/v1/projects/acme/cerrado/visibility", owner, `{"visibility":"public"}`); code != 403 {
		t.Errorf("visibilidad sin la marca: %d", code)
	}
	// El PATCH del proyecto tampoco deja pasar la visibilidad aunque el token lleve project.settings.
	if code, _, _ := m.send("PATCH", "/api/v1/projects/acme/cerrado", owner, `{"visibility":"public"}`); code != 400 {
		t.Errorf("visibilidad por PATCH: %d", code)
	}
	if p := m.project(t, "cerrado"); p.Visibility != "private" {
		t.Fatalf("visibilidad cambiada: %+v", p)
	}
	if rows, err := m.q.ListProjectRoles(ctx, m.priv.ID); err != nil || len(rows) != 1 {
		t.Fatalf("los accesos no debían cambiar: %v %v", rows, err)
	}
	if _, err := m.q.GetProject(ctx, store.GetProjectParams{OrgID: m.org.ID, Slug: "cerrado"}); err != nil {
		t.Fatalf("el proyecto no debía borrarse: %v", err)
	}
}

var uuidNil uuid.UUID

func tokensIn(owner store.User, project uuid.UUID, perms ...authz.Action) tokens.CreateInput {
	in := tokens.CreateInput{Owner: owner, Name: "t", Permissions: perms}
	if project != uuidNil {
		in.ProjectIDs = []uuid.UUID{project}
	}
	return in
}

// Un nombre que no vale se rechaza antes de tocar las secciones que vienen en la misma petición.
func TestCambiarProyectoNombreMaloNoTocaSecciones(t *testing.T) {
	m := withAccounts(t)
	const url = "/api/v1/projects/acme/cerrado"
	tok := m.token(t, m.ana, m.ana, authz.ProjectSettings, authz.ProjectRead)
	if code, obj, _ := m.send("PATCH", url, tok, `{"name":" ","sections":{"wiki":false}}`); code != 400 {
		t.Fatalf("nombre vacío: %d %v", code, obj)
	}
	p, err := m.q.GetProjectByID(context.Background(), m.priv.ID)
	if err != nil || p.WikiOff {
		t.Fatalf("las secciones no cambian: %v %v", p.WikiOff, err)
	}
}
