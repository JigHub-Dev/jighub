package api_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

type conSSO struct {
	*fixture
	other store.Organization
}

// conSSOPrevio deja a ana en una segunda organización sin SSO, con un proyecto privado suyo.
func conSSOPrevio(t *testing.T) *conSSO {
	t.Helper()
	ctx := context.Background()
	f := &conSSO{fixture: setup(t)}
	var err error
	if f.other, err = f.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"}); err != nil {
		t.Fatal(err)
	}
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.other.ID, UserID: f.ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	p, err := f.q.CreateProject(ctx, store.CreateProjectParams{OrgID: f.other.ID, Slug: "suyo", Name: "Suyo", JigdProject: "suyo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.other.ID, ProjectID: p.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *conSSO) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (f *conSSO) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := f.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *conSSO) requireSSO(t *testing.T) {
	t.Helper()
	f.exec(t, `UPDATE organizations SET require_sso = true WHERE id = $1`, f.org.ID)
}

// authorize deja hecho lo que hace la web: conexión activa, identidad y la autorización del token.
func (f *conSSO) authorize(t *testing.T, u store.User) {
	t.Helper()
	ctx := context.Background()
	var conn, identity, token uuid.UUID
	err := f.pool.QueryRow(ctx, `INSERT INTO sso_connections (org_id, issuer, client_id, client_secret_sealed, state) VALUES ($1, 'https://idp.example.com', 'c', '\x00', 'active')
ON CONFLICT (org_id) DO UPDATE SET state = 'active' RETURNING id`, f.org.ID).Scan(&conn)
	if err != nil {
		t.Fatal(err)
	}
	err = f.pool.QueryRow(ctx, `INSERT INTO identities (user_id, provider, subject) VALUES ($1, 'sso:' || $2::text, $3)
ON CONFLICT (provider, subject) DO UPDATE SET user_id = EXCLUDED.user_id RETURNING id`, u.ID, conn.String(), u.ID.String()).Scan(&identity)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT id FROM api_tokens WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1`, u.ID).Scan(&token); err != nil {
		t.Fatal(err)
	}
	f.exec(t, `INSERT INTO sso_token_authorizations (org_id, user_id, token_id, identity_id, connection_id) VALUES ($1, $2, $3, $4, $5)`,
		f.org.ID, u.ID, token, identity, conn)
}

func (f *conSSO) status(t *testing.T, path, token string, want int, code string) {
	t.Helper()
	got, obj, _, _ := f.get(path, token)
	if got != want || code != "" && errCode(obj) != code {
		t.Errorf("%s: %d %v; se esperaba %d %s", path, got, obj, want, code)
	}
}

const (
	ssoPrivate = "/api/v1/projects/acme/cerrado"
	ssoOther   = "/api/v1/projects/otra/suyo"
)

func TestTokenSinAutorizarConSSO(t *testing.T) {
	f := conSSOPrevio(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	f.status(t, ssoPrivate, ana, 200, "")
	f.requireSSO(t)
	if n := f.count(t, `SELECT count(*) FROM audit_events WHERE action = 'sso.token.required' AND resource_id = 'ana'`); n != 1 {
		t.Errorf("al exigir SSO se avisa una vez a quien tiene tokens: %d", n)
	}
	// Uno privado y uno que no existe contestan igual, con dónde se autoriza.
	for _, p := range []string{ssoPrivate, "/api/v1/projects/acme/no-existe"} {
		code, obj, _, _ := f.get(p, ana)
		msg, _ := obj["error"].(map[string]any)["message"].(string)
		if code != 403 || errCode(obj) != "sso_required" || !strings.Contains(msg, "https://hub.example.com/orgs/acme/autorizaciones") {
			t.Errorf("%s: %d %v", p, code, obj)
		}
	}
	// Lo público sigue y las otras organizaciones no se enteran.
	f.status(t, "/api/v1/projects/acme/abierto", ana, 200, "")
	f.status(t, ssoOther, ana, 200, "")
	_, _, arr, _ := f.get("/api/v1/projects", ana)
	if got := slugs(arr, "slug"); slices.Contains(got, "cerrado") || !slices.Contains(got, "abierto") || !slices.Contains(got, "suyo") {
		t.Errorf("la lista sin autorizar: %v", got)
	}

	f.authorize(t, f.ana)
	f.status(t, ssoPrivate, ana, 200, "")
	// La autorización es de un token, no de la persona.
	second := f.token(t, f.ana, f.ana, authz.ProjectRead)
	f.status(t, ssoPrivate, second, 403, "sso_required")
	// Sin nada público que listar: al miembro sin autorizar se le dice que falta SSO; a quien no es miembro, que no está.
	f.exec(t, `UPDATE projects SET visibility = 'private'`)
	f.status(t, "/api/v1/orgs/acme/projects", second, 403, "sso_required")
	f.status(t, "/api/v1/orgs/acme/projects", ana, 200, "")
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead)
	f.exec(t, `DELETE FROM org_members WHERE user_id = $1`, f.beto.ID)
	f.status(t, "/api/v1/orgs/acme/projects", beto, 404, "not_found")
}

func TestAutorizacionSSOSeAnula(t *testing.T) {
	for name, c := range map[string]struct {
		change  string
		audited int
	}{
		"sale de la organización": {`DELETE FROM org_members WHERE user_id = $1 AND org_id = (SELECT id FROM organizations WHERE slug = 'acme')`, 1},
		"desvincula el SSO":       {`DELETE FROM identities WHERE user_id = $1`, 1},
		"se desactiva la cuenta":  {`UPDATE users SET disabled_at = now() WHERE id = $1`, 1},
		"se borra la conexión":    {`DELETE FROM sso_connections WHERE $1::uuid IS NOT NULL`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			f := conSSOPrevio(t)
			f.token(t, f.ana, f.ana, authz.ProjectRead)
			f.requireSSO(t)
			f.authorize(t, f.ana)
			f.exec(t, c.change, f.ana.ID)
			if n := f.count(t, `SELECT count(*) FROM sso_token_authorizations`); n != 0 {
				t.Errorf("la autorización sigue: %d", n)
			}
			if n := f.count(t, `SELECT count(*) FROM audit_events WHERE action = 'sso.token.annulled'`); n != c.audited {
				t.Errorf("anotada %d veces", n)
			}
		})
	}
}

func TestConexionSSOApagadaNoDejaPasar(t *testing.T) {
	f := conSSOPrevio(t)
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead)
	f.requireSSO(t)
	f.authorize(t, f.ana)
	f.exec(t, `UPDATE sso_connections SET state = 'draft'`)
	f.status(t, ssoPrivate, ana, 403, "sso_required")
}

func TestAgentesYSSO(t *testing.T) {
	f := conSSOPrevio(t)
	ctx := context.Background()
	if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: f.ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	ci, err := f.acc.CreateAgent(ctx, f.caller(f.ana), accounts.AgentInput{Handle: "de-acme", Org: &f.org})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{ci.ID, f.bot.ID} {
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &id, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
	}
	org := f.token(t, ci, f.ana, authz.ProjectRead)
	mine := f.token(t, f.bot, f.ana, authz.ProjectRead)
	f.requireSSO(t)
	// El de la organización lo gobierna ella: lo emitido antes de exigirlo se corta, lo de después entra. El personal actúa por
	// ana y necesita su autorización.
	f.status(t, ssoPrivate, org, 403, "agent_access_closed")
	f.status(t, ssoPrivate, f.token(t, ci, f.ana, authz.ProjectRead), 200, "")
	f.status(t, ssoPrivate, mine, 403, "sso_required")
}

// Una lista que sale sin una organización que exige SSO lo dice, y solo a sus miembros.
func TestLasListasDicenDondeFaltaSSO(t *testing.T) {
	f := conSSOPrevio(t)
	ctx := context.Background()
	const header = "X-Jighub-SSO-Pendiente"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.OrgRead)
	noProjects := f.token(t, f.ana, f.ana, authz.UserRead)
	limited, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "corto", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead)
	other := f.token(t, f.bot, f.ana, authz.ProjectRead)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.OrgRead)
	f.exec(t, `DELETE FROM org_members WHERE user_id = $1`, f.beto.ID)
	says := func(name, path, token, want string) {
		t.Helper()
		code, obj, _, h := f.get(path, token)
		if code != 200 || h.Get(header) != want {
			t.Errorf("%s %s: %d «%s» %v; se esperaba «%s»", name, path, code, h.Get(header), obj, want)
		}
	}
	paths := []string{"/api/v1/projects", "/api/v1/orgs"}
	for _, p := range paths {
		says("sin exigir SSO", p, ana, "")
	}
	f.requireSSO(t)
	for _, p := range paths {
		says("miembro", p, ana, "acme")
		says("quien no es miembro", p, beto, "")
	}
	says("sin cuenta", "/api/v1/projects", "", "")
	says("token sin leer proyectos", "/api/v1/projects", noProjects, "")
	says("token limitado a otros", "/api/v1/projects", limited, "")
	says("agente sin nada que le falte", "/api/v1/projects", other, "")
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.priv.ID, UserID: &f.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	says("agente de un miembro", "/api/v1/projects", agent, "acme")
	// authorize autoriza el último token emitido a la persona.
	second := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.OrgRead)
	f.authorize(t, f.ana)
	says("otro token de la misma persona", "/api/v1/projects", ana, "acme")
	ana = second
	for _, p := range paths {
		says("autorizado", p, ana, "")
	}
	f.exec(t, `DELETE FROM org_members WHERE user_id = $1 AND org_id = $2`, f.ana.ID, f.org.ID)
	says("agente de quien salió", "/api/v1/projects", agent, "")
}

// Lo mismo cuando la organización exige un segundo factor y la cuenta no lo tiene.
func TestLasListasDicenDondeFaltanLosDosPasos(t *testing.T) {
	f := conSSOPrevio(t)
	ctx := context.Background()
	const header = "X-Jighub-Dos-Pasos-Pendiente"
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.OrgRead)
	noProjects := f.token(t, f.ana, f.ana, authz.UserRead)
	limited, _, err := f.tok.Create(ctx, f.caller(f.ana), tokens.CreateInput{Owner: f.ana, Name: "corto", Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: []uuid.UUID{f.pub.ID}})
	if err != nil {
		t.Fatal(err)
	}
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead)
	other := f.token(t, f.bot, f.ana, authz.ProjectRead)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.OrgRead)
	f.exec(t, `DELETE FROM org_members WHERE user_id = $1`, f.beto.ID)
	says := func(name, path, token, want string) {
		t.Helper()
		code, obj, _, h := f.get(path, token)
		if code != 200 || h.Get(header) != want {
			t.Errorf("%s %s: %d «%s» %v; se esperaba «%s»", name, path, code, h.Get(header), obj, want)
		}
	}
	paths := []string{"/api/v1/projects", "/api/v1/orgs"}
	for _, p := range paths {
		says("sin exigirlos", p, ana, "")
	}
	f.exec(t, `UPDATE organizations SET require_strong_auth = true WHERE id = $1`, f.org.ID)
	for _, p := range paths {
		says("miembro", p, ana, "acme")
		says("quien no es miembro", p, beto, "")
	}
	says("sin cuenta", "/api/v1/projects", "", "")
	says("token sin leer proyectos", "/api/v1/projects", noProjects, "")
	says("token limitado a otros", "/api/v1/projects", limited, "")
	says("agente de un miembro", "/api/v1/projects", other, "acme")
	f.exec(t, `INSERT INTO user_totp (user_id, secret_sealed, confirmed_at) VALUES ($1, '\x00', now())`, f.ana.ID)
	for _, p := range paths {
		says("con los dos pasos", p, ana, "")
	}
	says("agente con su responsable al día", "/api/v1/projects", agent, "")
}
