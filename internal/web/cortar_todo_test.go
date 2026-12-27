package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func (e *env) fichaDe(t *testing.T, handle, name string) string {
	t.Helper()
	u := mustUser(t, e, handle)
	var id string
	if err := e.pl.QueryRow(context.Background(), `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, created_by, expires_at)
		VALUES ($1, $2, 'jh_pat_x', sha256(convert_to($2, 'UTF8')), '{project.read}', $1, now() + interval '1 day') RETURNING id::text`, u.ID, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestElRegistroDeUnaCredencialEsDeQuienEs(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.addUser(t, "beto", "reader", false)
	mine, theirs := e.fichaDe(t, "ana", "la-de-ana"), e.fichaDe(t, "beto", "la-de-beto")
	beto := mustUser(t, e, "beto")
	e.sql(t, `INSERT INTO audit_events (actor_id, action, resource_kind, resource_id, ip, token_id) VALUES ($1, 'token.exchanged', 'token', $2, '198.51.100.20', $3)`,
		beto.ID, uuid.NewString(), theirs)
	ana := mustUser(t, e, "ana")
	e.sql(t, `INSERT INTO audit_events (actor_id, action, resource_kind, resource_id, ip, token_id) VALUES ($1, 'token.exchanged', 'token', $2, '198.51.100.21', $3)`,
		ana.ID, uuid.NewString(), mine)

	expect(t, e.get(t, "/ajustes/registro?credencial="+mine), 200, "Todo lo de «la-de-ana»", "198.51.100.21", "con «la-de-ana»")
	b := expect(t, e.get(t, "/ajustes/registro?credencial="+theirs), 200, "No hay un token ni una sesión tuya")
	if strings.Contains(b, "la-de-beto") || strings.Contains(b, "198.51.100.20") {
		t.Fatal("enseña lo de otra cuenta")
	}
	// Las entradas desde jig solo salen al mirar una credencial: en el registro general serían casi todo.
	if b := body(e.get(t, "/ajustes/registro")); strings.Contains(b, "198.51.100.21") {
		t.Error("el registro general no cambia")
	}
}

func TestCerrarYQuitarUnaPasskeyPideConfirmar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.sql(t, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) SELECT '\x0102', id, 'del-portatil', '{}' FROM users WHERE handle = 'ana'`)
	e.sql(t, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) SELECT '\x0304', id, 'del-telefono', '{}' FROM users WHERE handle = 'ana'`)
	e.fichaDe(t, "ana", "ci")
	other, phone := e.sesionSinConfirmar(t, "ana"), e.sesionSinConfirmar(t, "ana")
	expect(t, e.get(t, "/ajustes/sesiones"), 200, `name="passkey"`, "del-portatil", "Qué hizo", "/ajustes/registro")
	keys := func() int { return e.cuenta(t, `SELECT count(*) FROM webauthn_credentials`) }
	form := url.Values{"revocar": {"1"}, "passkey": {"AQI"}}

	recent := e.cookie
	e.cookie = phone
	expect(t, e.cpost(t, "/ajustes/sesiones/cerrar-otras", form), 200, pideConfirmar)
	if keys() != 2 || !e.alive(other.Value) || e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL`) != 1 {
		t.Fatal("sin confirmar no se corta nada")
	}
	e.cookie = recent
	expect(t, e.cpost(t, "/ajustes/sesiones/cerrar-otras", form), 303)
	if keys() != 1 || e.alive(other.Value) || e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL`) != 0 {
		t.Fatal("confirmado, se corta todo")
	}
	// Lo cortado se sigue viendo, con su registro.
	expect(t, e.get(t, "/ajustes/sesiones"), 200, "Cerrado en los últimos 30 días", "ci", "Qué hizo")
}

func TestQuitarTodosLosAccesosDeUnaCuenta(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.addUser(t, "beto", "reader", false)
	e.addUser(t, "carla", "reader", false)
	e.fichaDe(t, "beto", "uno")
	e.fichaDe(t, "beto", "dos")
	e.fichaDe(t, "carla", "tres")
	cortes := func() int { return e.cuenta(t, `SELECT count(*) FROM api_token_org_cuts`) }
	const page, all = "/orgs/equipo/accesos/tokens", "/orgs/equipo/accesos/tokens/quitar-todo"

	owner := e.cookie
	e.cookie = e.loginAs(t, "carla")
	if w := e.cpost(t, all, url.Values{"cuenta": {"beto"}}); w.Code == 303 && cortes() > 0 || cortes() != 0 {
		t.Fatalf("quien no es dueño no quita nada: %d", w.Code)
	}
	e.cookie = owner
	if w := e.cpost(t, all, url.Values{}); w.Code != 404 || cortes() != 0 {
		t.Fatalf("sin cuenta no se quita lo de toda la organización: %d", w.Code)
	}
	expect(t, e.get(t, "/orgs/equipo/miembros"), 200, page+"?cuenta=beto")
	expect(t, e.get(t, page+"?cuenta=beto"), 200, "Quitar todos los accesos de @beto", "/orgs/equipo/auditoria?actor=beto", "no se cierran desde aquí")
	if w := e.cpost(t, all, url.Values{"cuenta": {"@Beto"}}); w.Code != 303 || cortes() != 2 {
		t.Fatalf("quitar lo de beto: %d, cortes %d", w.Code, cortes())
	}
}

// ficha del registro: la página y la descarga de una credencial.
func (e *env) registroDe(t *testing.T, id string) (page, csv string) {
	t.Helper()
	page = expect(t, e.get(t, "/ajustes/registro?credencial="+id), 200)
	csv = expect(t, e.get(t, "/ajustes/registro.csv?credencial="+id), 200)
	return page, csv
}

func sinNinguno(t *testing.T, where, s string, forbidden ...string) {
	t.Helper()
	for _, f := range forbidden {
		if strings.Contains(s, f) {
			t.Errorf("%s: enseña %q", where, f)
		}
	}
}

func (e *env) linea(t *testing.T, actor uuid.UUID, action, org, kind, resource, detail, ip, token string) {
	t.Helper()
	e.sql(t, `INSERT INTO audit_events (actor_id, action, org_id, resource_kind, resource_id, detail, ip, token_id)
		VALUES ($1, $2, (SELECT id FROM organizations WHERE slug = $3), $4, $5, $6::jsonb, $7, NULLIF($8, '')::uuid)`, actor, action, org, kind, resource, detail, ip, token)
}

func TestLoQueHizoOtraPersonaNoEnsenaSusDatos(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	beto := e.addUser(t, "beto", "reader", false)
	id := e.fichaDe(t, "beto", "la-de-beto")
	expect(t, e.cpost(t, "/orgs/equipo/accesos/tokens/quitar-todo", url.Values{"cuenta": {"beto"}}), 303)
	// La misma línea con datos que solo son de quien lo quitó, para ver que no salen.
	e.linea(t, mustUser(t, e, "ana").ID, "token.org_access.removed", "equipo", "token", id, `{"navegador":"navegador-ajeno","nota":"nota-ajena"}`, "198.51.100.77", "")
	e.cookie = e.loginAs(t, "beto")
	page, csv := e.registroDe(t, id)
	if !strings.Contains(page, "con «la-de-beto»") || !strings.Contains(csv, "token.org_access.removed") {
		t.Fatal("quien sigue en la organización ve que le cortaron el acceso")
	}
	general := body(e.get(t, "/ajustes/registro")) + body(e.get(t, "/ajustes/registro.csv"))
	for where, s := range map[string]string{"página": page, "descarga": csv, "general": general} {
		sinNinguno(t, where, s, "198.51.100.77", "navegador-ajeno", "nota-ajena", "@ana")
	}
	// Fuera de la organización, ni la línea ni su nombre.
	e.sql(t, `DELETE FROM org_members WHERE user_id = $1`, beto.ID)
	if _, csv := e.registroDe(t, id); strings.Contains(csv, "token.org_access.removed") || strings.Contains(csv, "equipo") {
		t.Errorf("ya no está en la organización: %s", csv)
	}
}

func TestElRegistroPorCredencialNoNombraLoQueNoSePuedeLeer(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	beto := e.addUser(t, "beto", "reader", false)
	carla := e.addUser(t, "carla", "reader", false)
	owner := e.cookie
	e.cookie = e.loginAs(t, "beto")
	expect(t, e.cpost(t, "/ajustes/agentes", url.Values{"handle": {"robot"}, "nombre": {"Robot"}, "responsable": {"yo"}}), 303)
	mine, agents, theirs := e.fichaDe(t, "beto", "la-mia"), e.fichaDe(t, "robot", "la-del-robot"), e.fichaDe(t, "carla", "la-de-carla")
	var grant string
	if err := e.pl.QueryRow(context.Background(), `INSERT INTO oauth_grants (app_id, user_id, scopes, approved_by, jkt, machine)
		SELECT id, $1, '{project.read}', $2, 'k', 'maquina-de-otra' FROM oauth_apps WHERE client_id = 'jig' RETURNING id::text`, carla.ID, beto.ID).Scan(&grant); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `DELETE FROM org_members WHERE user_id = $1`, beto.ID)
	robot := mustUser(t, e, "robot")
	e.linea(t, robot.ID, "project.updated", "equipo", "project", "cosa-oculta", `{"nombre":"titulo-oculto"}`, "198.51.100.30", agents)
	e.linea(t, beto.ID, "project.updated", "equipo", "project", "otra-oculta", `{"nombre":"titulo-reservado"}`, "198.51.100.32", mine)
	e.linea(t, carla.ID, "token.exchanged", "", "token", "x", `{"aud":"jigd"}`, "198.51.100.31", grant)

	for id, ip := range map[string]string{agents: "198.51.100.30", mine: "198.51.100.32"} {
		page, csv := e.registroDe(t, id)
		if !strings.Contains(page, ip) || !strings.Contains(csv, "project.updated") {
			t.Errorf("lo hecho con la credencial sale, con desde dónde: %s", csv)
		}
		for where, s := range map[string]string{"página": page, "descarga": csv} {
			sinNinguno(t, where, s, "cosa-oculta", "titulo-oculto", "otra-oculta", "titulo-reservado")
		}
		sinNinguno(t, "descarga", csv, "equipo")
	}
	for _, id := range []string{theirs, grant, uuid.NewString()} {
		page, csv := e.registroDe(t, id)
		if !strings.Contains(page, "No hay un token ni una sesión tuya") || strings.Count(strings.TrimSpace(csv), "\n") != 0 {
			t.Errorf("una credencial ajena o inventada no devuelve nada: %s", csv)
		}
		sinNinguno(t, "página", page, "la-de-carla", "maquina-de-otra", "198.51.100.31")
	}
	e.cookie = owner
}

func TestQuitarTodoPideLoMismoQueCadaAcceso(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	beto := e.addUser(t, "beto", "reader", false)
	e.addUser(t, "marta", "maintainer", false)
	e.addUser(t, "carla", "reader", false)
	one := e.fichaDe(t, "beto", "uno")
	e.fichaDe(t, "beto", "dos")
	e.sql(t, `INSERT INTO organizations (slug, name, private) VALUES ('otra', 'Otra', false)`)
	e.sql(t, `INSERT INTO org_members (org_id, user_id, role) SELECT id, $1, 'reader' FROM organizations WHERE slug = 'otra'`, beto.ID)
	const all, each = "/orgs/equipo/accesos/tokens/quitar-todo", "/orgs/equipo/accesos/tokens/"
	form := url.Values{"cuenta": {"beto"}}
	cuts := func() int { return e.cuenta(t, `SELECT count(*) FROM api_token_org_cuts`) }
	refused := func(why string) {
		t.Helper()
		for _, path := range []string{each + one + "/quitar", all} {
			w := e.cpost(t, path, form)
			if cuts() != 0 {
				t.Fatalf("%s: %s quitó el acceso (%d)", why, path, w.Code)
			}
		}
	}
	owner := e.cookie
	for _, who := range []string{"carla", "marta"} {
		e.cookie = e.loginAs(t, who)
		refused(who)
	}
	e.cookie = e.sesionSinConfirmar(t, "ana")
	for _, path := range []string{each + one + "/quitar", all} {
		expect(t, e.cpost(t, path, form), 200, pideConfirmar)
	}
	if cuts() != 0 {
		t.Fatal("sin confirmar no se quita nada")
	}
	e.cookie = owner
	e.sql(t, `UPDATE organizations SET require_strong_auth = true WHERE slug = 'equipo'`)
	refused("sin el segundo factor que pide la organización")
	e.sql(t, `UPDATE organizations SET require_strong_auth = false WHERE slug = 'equipo'`)
	expect(t, e.cpost(t, all, form), 303)
	if cuts() != 2 {
		t.Fatalf("cortes: %d", cuts())
	}
	if n := e.cuenta(t, `SELECT count(*) FROM api_token_org_cuts c JOIN organizations o ON o.id = c.org_id WHERE o.slug <> 'equipo'`); n != 0 {
		t.Errorf("toca otra organización: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events a JOIN organizations o ON o.id = a.org_id
		WHERE a.action = 'token.org_access.removed' AND o.slug = 'equipo'`); n != 2 {
		t.Errorf("apuntados: %d", n)
	}
}

func TestCortarNuncaDejaLaCuentaSinComoEntrar(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ana := mustUser(t, e, "ana")
	e.sql(t, `DELETE FROM identities WHERE user_id = $1`, ana.ID)
	e.sql(t, `INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ('\x0102', $1, 'la-unica', '{}')`, ana.ID)
	e.fichaDe(t, "ana", "ci")
	other := e.loginAs(t, "ana")
	intact := func(why string) {
		t.Helper()
		if e.cuenta(t, `SELECT count(*) FROM webauthn_credentials`) != 1 || !e.alive(other.Value) ||
			e.cuenta(t, `SELECT count(*) FROM api_tokens WHERE revoked_at IS NULL`) != 1 {
			t.Fatalf("%s: cambió algo", why)
		}
	}
	if b := body(e.get(t, "/ajustes/sesiones")); strings.Contains(b, `name="passkey"`) {
		t.Error("con una sola forma de entrar no se ofrece quitarla")
	}
	form := url.Values{"revocar": {"1"}, "passkey": {"AQI"}}
	for _, path := range []string{"/ajustes/sesiones/cerrar-otras", "/ajustes/seguridad/asegurar"} {
		e.cpost(t, path, form)
		intact(path)
	}
	recent := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")
	for _, path := range []string{"/ajustes/sesiones/cerrar-otras", "/ajustes/seguridad/asegurar"} {
		expect(t, e.cpost(t, path, form), 200, pideConfirmar)
		intact("sin confirmar " + path)
	}
	e.cookie = recent
}
