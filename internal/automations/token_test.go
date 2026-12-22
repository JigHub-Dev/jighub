package automations_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

var (
	assignAna = automations.Input{Trigger: "labeled", Action: "assign", Label: "fallo", Assignee: "ana"}
	wide      = []authz.Action{authz.ProjectRead, authz.ProjectSettings, authz.ProjectLand}
)

func (e env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// pat crea un token personal de u y devuelve con qué actúa quien lo usa.
func (e env) pat(t *testing.T, u store.User, name string, projects []uuid.UUID, perms ...authz.Action) (uuid.UUID, authz.Actor) {
	t.Helper()
	list := make([]string, len(perms))
	for i, p := range perms {
		list[i] = string(p)
	}
	row, err := e.q.CreateToken(context.Background(), store.CreateTokenParams{UserID: u.ID, Name: name, Prefix: name, TokenHash: []byte(name),
		Permissions: list, ProjectIds: projects, CreatedBy: &e.ana.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}})
	if err != nil {
		t.Fatal(err)
	}
	return row.ID, authz.ActorOf(u).WithToken(tokens.ScopeOf(row))
}

// state es si la regla sigue encendida, por qué se apagó y qué token la limita.
func (e env) state(t *testing.T, rule uuid.UUID) (on bool, reason, kind string, ref *uuid.UUID) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `SELECT enabled, disabled_reason, token_kind, token_ref FROM automation_rules WHERE id = $1`, rule).
		Scan(&on, &reason, &kind, &ref); err != nil {
		t.Fatal(err)
	}
	return
}

// apagada comprueba que la pasada no hace nada y deja la regla apagada por ese motivo.
func (e env) apagada(t *testing.T, rule uuid.UUID, reason string) {
	t.Helper()
	n := e.issue(t, "después")
	e.label(t, n)
	if got := e.run(t); got != 0 || len(e.assignees(t, n)) != 0 {
		t.Fatalf("actuó: %d", got)
	}
	if on, why, _, _ := e.state(t, rule); on || why != reason {
		t.Fatalf("encendida %v, motivo %q; se esperaba %q", on, why, reason)
	}
}

func (e env) actua(t *testing.T) {
	t.Helper()
	n := e.issue(t, "después")
	e.label(t, n)
	if got := e.run(t); got != 1 || len(e.assignees(t, n)) != 1 {
		t.Fatalf("no actuó: %d", got)
	}
}

func (e env) createAs(t *testing.T, actor authz.Actor) automations.Rule {
	t.Helper()
	r, err := e.svc.Create(context.Background(), actor, e.cp, assignAna)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestTokenEstrechoNoCreaNiEnciende(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	_, narrow := e.pat(t, e.ana, "sin-land", nil, authz.ProjectRead, authz.ProjectSettings)
	if _, err := e.svc.Create(ctx, narrow, e.cp, assignAna); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("asignar sin project.land: %v", err)
	}
	if _, err := e.svc.Preview(ctx, narrow, e.cp, assignAna); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("vista previa sin project.land: %v", err)
	}
	other, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "internal"})
	if err != nil {
		t.Fatal(err)
	}
	_, elsewhere := e.pat(t, e.ana, "de-otro", []uuid.UUID{other.ID}, wide...)
	if _, err := e.svc.Create(ctx, elsewhere, e.cp, assignAna); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("token de otro proyecto: %v", err)
	}
	if r, err := e.svc.Create(ctx, narrow, e.cp, automations.Input{Trigger: "stale", Action: "notify", Days: 7}); err != nil || !r.TokenLimited() {
		t.Fatalf("avisar no pide project.land: %v, %v", r.TokenLimited(), err)
	}
	r := e.createAs(t, authz.ActorOf(e.ana))
	if _, err := e.svc.SetEnabled(ctx, authz.ActorOf(e.ana), e.cp, r.ID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetEnabled(ctx, narrow, e.cp, r.ID, true); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("encender sin project.land: %v", err)
	}
	if on, _, _, _ := e.state(t, r.ID); on {
		t.Fatal("quedó encendida")
	}
}

func TestTokenQueDejaDeValerApagaLaRegla(t *testing.T) {
	for name, c := range map[string]struct{ sql, reason string }{
		"revocado":          {`UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, automations.ReasonToken},
		"caducado":          {`UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE id = $1`, automations.ReasonToken},
		"borrado":           {`DELETE FROM api_tokens WHERE id = $1`, automations.ReasonToken},
		"alcance recortado": {`UPDATE api_tokens SET permissions = '{project.read,project.settings}' WHERE id = $1`, automations.ReasonToken},
		"otro proyecto":     {`UPDATE api_tokens SET project_ids = ARRAY[gen_random_uuid()] WHERE id = $1`, automations.ReasonToken},
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			id, actor := e.pat(t, e.ana, "ci", nil, wide...)
			r := e.createAs(t, actor)
			e.actua(t)
			e.exec(t, c.sql, id)
			e.apagada(t, r.ID, c.reason)
			// Borrado o no, la marca de que vino de un token se queda: nunca pasa a «sin límite».
			if _, _, kind, ref := e.state(t, r.ID); kind != "pat" || ref == nil || *ref != id {
				t.Fatalf("límite perdido: %q, %v", kind, ref)
			}
		})
	}
}

// Una regla limitada no gana lo que el token tenga de más después: manda lo que se guardó.
func TestElTokenAmpliadoNoAmpliaLaRegla(t *testing.T) {
	e := setup(t)
	id, actor := e.pat(t, e.ana, "ci", nil, wide...)
	r := e.createAs(t, actor)
	e.exec(t, `UPDATE automation_rules SET token_perms = '{project.read,project.settings}' WHERE id = $1`, r.ID)
	e.exec(t, `UPDATE api_tokens SET permissions = '{project.read,project.settings,project.land}' WHERE id = $1`, id)
	e.apagada(t, r.ID, automations.ReasonToken)
}

func TestCuentaQuePierdeElAccesoConReglaDeToken(t *testing.T) {
	e := setup(t)
	_, actor := e.pat(t, e.ana, "ci", nil, wide...)
	r := e.createAs(t, actor)
	e.exec(t, `UPDATE org_members SET role = 'reader' WHERE user_id = $1`, e.ana.ID)
	e.apagada(t, r.ID, automations.ReasonOwner)
}

func TestEncenderConOtroTokenYQuitarElLimite(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	session := authz.ActorOf(e.ana)
	first, a := e.pat(t, e.ana, "uno", nil, wide...)
	second, b := e.pat(t, e.ana, "dos", []uuid.UUID{e.p.ID}, wide...)
	r := e.createAs(t, a)
	// Encender la que ya está encendida no cambia nada, ni con otro token ni con la sesión.
	for _, actor := range []authz.Actor{b, session} {
		if changed, err := e.svc.SetEnabled(ctx, actor, e.cp, r.ID, true); err != nil || changed {
			t.Fatalf("ya encendida: %v, %v", changed, err)
		}
	}
	if _, _, _, ref := e.state(t, r.ID); ref == nil || *ref != first {
		t.Fatalf("cambió de token: %v", ref)
	}
	toggle := func(actor authz.Actor, on bool) {
		t.Helper()
		if changed, err := e.svc.SetEnabled(ctx, actor, e.cp, r.ID, on); err != nil || !changed {
			t.Fatalf("encender %v: %v, %v", on, changed, err)
		}
	}
	toggle(a, false)
	toggle(b, true)
	if _, _, _, ref := e.state(t, r.ID); ref == nil || *ref != second {
		t.Fatalf("no tomó el segundo token: %v", ref)
	}
	e.exec(t, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, first)
	e.actua(t)
	e.exec(t, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, second)
	e.apagada(t, r.ID, automations.ReasonToken)
	toggle(session, true)
	if _, _, kind, ref := e.state(t, r.ID); kind != "" || ref != nil {
		t.Fatalf("la sesión no quitó el límite: %q, %v", kind, ref)
	}
	e.actua(t)
}

func TestReglaDeUnAgente(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "Bot", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	// Sin token, un agente no deja una regla sin límite: no es una sesión de persona.
	if _, err := e.svc.Create(ctx, authz.ActorOf(bot), e.cp, assignAna); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("agente sin token: %v", err)
	}
	_, narrow := e.pat(t, bot, "bot-corto", nil, authz.ProjectRead, authz.ProjectSettings)
	if _, err := e.svc.Create(ctx, narrow, e.cp, assignAna); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("agente sin project.land: %v", err)
	}
	id, actor := e.pat(t, bot, "bot-ancho", nil, wide...)
	r := e.createAs(t, actor)
	if !r.TokenLimited() {
		t.Fatal("sin límite")
	}
	e.actua(t)
	e.exec(t, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, id)
	e.apagada(t, r.ID, automations.ReasonToken)
}

// Un agente de una organización privada no actúa fuera de ella, tampoco por una regla ya guardada.
func TestReglaDeUnAgenteDeOrganizacionPrivada(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	casa, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "casa", Name: "Casa"})
	if err != nil {
		t.Fatal(err)
	}
	e.exec(t, `UPDATE organizations SET private = false WHERE id = $1`, casa.ID)
	e.exec(t, `INSERT INTO org_members (org_id, user_id, role) VALUES ($1, $2, 'maintainer')`, casa.ID, e.ana.ID)
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-casa", DisplayName: "Bot", ResponsibleOrgID: &casa.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	_, actor := e.pat(t, bot, "casa", nil, wide...)
	r := e.createAs(t, actor)
	e.exec(t, `UPDATE organizations SET private = true WHERE id = $1`, casa.ID)
	e.apagada(t, r.ID, automations.ReasonOwner)
	if _, err := e.svc.SetEnabled(ctx, actor, e.cp, r.ID, true); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("encender fuera de su organización: %v", err)
	}
}

func TestReglaConTokenDeAplicacion(t *testing.T) {
	for name, sql := range map[string]string{
		"autorización revocada": `UPDATE oauth_grants SET revoked_at = now() WHERE id = $1`,
		"autorización borrada":  `DELETE FROM oauth_grants WHERE id = $1`,
		"tokens vencidos":       `UPDATE oauth_tokens SET expires_at = now() - interval '1 minute' WHERE grant_id = $1`,
		"otra organización":     `UPDATE oauth_grants SET org_ids = ARRAY[gen_random_uuid()] WHERE id = $1`,
		"alcance recortado":     `UPDATE oauth_grants SET scopes = '{project.read,project.settings}' WHERE id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			ctx := context.Background()
			scopes := []string{string(authz.ProjectRead), string(authz.ProjectSettings), string(authz.ProjectLand)}
			var app, grant, token uuid.UUID
			scan := func(into *uuid.UUID, q string, args ...any) {
				t.Helper()
				if err := e.pool.QueryRow(ctx, q, args...).Scan(into); err != nil {
					t.Fatal(err)
				}
			}
			scan(&app, `INSERT INTO oauth_apps (client_id, name, dynamic, confidential, redirect_uris, scopes)
VALUES ('app', 'App', true, false, '{http://127.0.0.1/cb}', $1) RETURNING id`, scopes)
			scan(&grant, `INSERT INTO oauth_grants (app_id, user_id, scopes) VALUES ($1, $2, $3) RETURNING id`, app, e.ana.ID, scopes)
			scan(&token, `INSERT INTO oauth_tokens (grant_id, kind, token_hash, scopes, expires_at)
VALUES ($1, 'access', 'h', $2, now() + interval '1 hour') RETURNING id`, grant, scopes)
			actor := authz.ActorOf(e.ana).WithToken(authz.TokenScope{ID: token, Permissions: map[authz.Action]bool{
				authz.ProjectRead: true, authz.ProjectSettings: true, authz.ProjectLand: true}})
			r := e.createAs(t, actor)
			if _, _, kind, ref := e.state(t, r.ID); kind != "oauth" || ref == nil || *ref != grant {
				t.Fatalf("límite: %q, %v", kind, ref)
			}
			e.actua(t)
			e.exec(t, sql, grant)
			e.apagada(t, r.ID, automations.ReasonToken)
		})
	}
}

func TestBorrarYCrearNoReiniciaElTope(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	for range automations.RuleHourly {
		e.stale(t, e.issue(t, "quieto"), 10)
	}
	in := automations.Input{Trigger: "stale", Action: "notify", Days: 7}
	r := e.create(t, in)
	if a, b := e.run(t), e.run(t); a+b != automations.RuleHourly {
		t.Fatalf("pasadas: %d, %d", a, b)
	}
	if err := e.svc.Delete(ctx, authz.ActorOf(e.ana), e.cp, r.ID); err != nil {
		t.Fatal(err)
	}
	e.create(t, in)
	if got := e.run(t); got != 0 {
		t.Fatalf("la nueva se saltó el tope: %d", got)
	}
	if k := e.count(t, `SELECT count(*) FROM audit_events WHERE action IN ('automation.created', 'automation.deleted')`); k != 3 {
		t.Fatalf("auditoría: %d", k)
	}
}

// Una regla de «sin actividad» busca issues cada hora, pero el token se mira en cada pasada: no se queda encendida.
func TestTokenRevocadoApagaLaDeParadosSinEsperarLaHora(t *testing.T) {
	e := setup(t)
	id, actor := e.pat(t, e.ana, "ci", nil, wide...)
	r, err := e.svc.Create(context.Background(), actor, e.cp, automations.Input{Trigger: "stale", Action: "notify", Days: 7})
	if err != nil {
		t.Fatal(err)
	}
	e.run(t)
	e.exec(t, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1`, id)
	// Ha pasado un minuto: la búsqueda de parados aún no toca.
	e.exec(t, `UPDATE automation_rules SET checked_at = checked_at - interval '1 minute'`)
	if _, err := e.svc.RunDue(context.Background()); err != nil {
		t.Fatal(err)
	}
	if on, why, _, _ := e.state(t, r.ID); on || why != automations.ReasonToken {
		t.Fatalf("encendida %v, motivo %q", on, why)
	}
}
