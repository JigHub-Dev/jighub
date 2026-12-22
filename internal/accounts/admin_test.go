package accounts_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func (e *env) seedSessionAndToken(t *testing.T, u store.User) {
	t.Helper()
	ctx := context.Background()
	if _, err := e.pool.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at) VALUES (sha256($1::bytea), $2, now() + interval '1 day')`, []byte("sesion-"+u.Handle), u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, expires_at) VALUES ($1, 'ci', 'jh_pat_x', sha256($2::bytea), ARRAY['project.read'], now() + interval '10 days')`, u.ID, []byte("tok-"+u.Handle)); err != nil {
		t.Fatal(err)
	}
}

func (e *env) countOf(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestAdministracionSoloParaElAdministrador(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, who := range []store.User{e.owner, e.maint, e.reader, e.outsider} {
		c := e.caller(who)
		if _, err := e.svc.AdminOverview(ctx, c); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s ve el panel: %v", who.Handle, err)
		}
		if _, _, err := e.svc.AdminAccounts(ctx, c, accounts.AccountFilter{}, 0); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s lista cuentas: %v", who.Handle, err)
		}
		if _, err := e.svc.AdminOrgs(ctx, c, ""); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s lista organizaciones: %v", who.Handle, err)
		}
		if _, _, err := e.svc.AdminOrg(ctx, c, "acme"); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s ve miembros: %v", who.Handle, err)
		}
		if _, err := e.svc.AdminSetDisabled(ctx, c, "lector", true); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s desactiva: %v", who.Handle, err)
		}
		if _, err := e.svc.AdminSetInstanceAdmin(ctx, c, who.Handle, true); accounts.KindOf(err) != accounts.KindForbidden {
			t.Errorf("%s se hace administrador: %v", who.Handle, err)
		}
		called := false
		if _, err := e.svc.AdminRotateKeys(ctx, c, func(context.Context) (string, error) { called = true; return "k", nil }); accounts.KindOf(err) != accounts.KindForbidden || called {
			t.Errorf("%s rota claves: %v (llamada %v)", who.Handle, err, called)
		}
	}
	// Nada cambió y los intentos quedaron anotados.
	if u, _ := e.q.GetUser(ctx, e.reader.ID); u.DisabledAt.Valid {
		t.Fatal("un intento denegado desactivó la cuenta")
	}
	// Los rechazos iguales se agrupan: una línea por cuenta y por cosa pedida (panel, cuentas, organizaciones y claves), y
	// al cerrar la ventana los demás quedan contados en resúmenes. Entre las dos están los 28 intentos.
	const denied = ` FROM audit_events WHERE action = 'access.denied' AND resource_kind = 'instance'`
	if n := e.countOf(t, `SELECT count(DISTINCT (actor_id, resource_id))`+denied); n != 16 {
		t.Fatalf("intentos denegados distintos anotados: %d", n)
	}
	audit.Flush(ctx)
	if n := e.countOf(t, `SELECT coalesce(sum(coalesce((detail->>'repetidos')::int, 1)), 0)`+denied); n != 28 {
		t.Fatalf("intentos denegados contados: %d", n)
	}
}

func TestAdministracionPanelListasYOrganizaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ag, err := e.svc.CreateAgent(ctx, e.caller(e.owner), accounts.AgentInput{Handle: "robot", DisplayName: "Robot", Org: &e.org, OrgRole: authz.RoleContributor})
	if err != nil {
		t.Fatal(err)
	}
	e.seedSessionAndToken(t, e.owner)
	ov, err := e.svc.AdminOverview(ctx, e.caller(e.admin))
	if err != nil {
		t.Fatal(err)
	}
	if ov.Persons != 5 || ov.Agents != 1 || ov.Admins != 1 || ov.Orgs != 1 || ov.Projects != 1 || ov.Tokens != 1 || ov.Sessions != 1 || ov.Disabled != 0 {
		t.Fatalf("cifras: %+v", ov)
	}
	// Búsqueda por nombre y por usuario, tipo y estado.
	rows, _, err := e.svc.AdminAccounts(ctx, e.caller(e.admin), accounts.AccountFilter{Text: "ROB"}, 0)
	if err != nil || len(rows) != 1 || rows[0].Handle != ag.Handle {
		t.Fatalf("buscar «ROB»: %v %v", rows, err)
	}
	rows, _, _ = e.svc.AdminAccounts(ctx, e.caller(e.admin), accounts.AccountFilter{Kind: "agent"}, 0)
	if len(rows) != 1 {
		t.Fatalf("agentes: %d", len(rows))
	}
	rows, _, _ = e.svc.AdminAccounts(ctx, e.caller(e.admin), accounts.AccountFilter{State: "administradora"}, 0)
	if len(rows) != 1 || rows[0].Handle != "admin" {
		t.Fatalf("administradoras: %v", rows)
	}
	rows, _, _ = e.svc.AdminAccounts(ctx, e.caller(e.admin), accounts.AccountFilter{Text: "dueno"}, 0)
	if len(rows) != 1 || rows[0].Sessions != 1 || rows[0].Tokens != 1 || rows[0].Orgs != 1 {
		t.Fatalf("detalle de una cuenta: %+v", rows)
	}
	if _, _, err := e.svc.AdminAccounts(ctx, e.caller(e.admin), accounts.AccountFilter{Kind: "robot"}, 0); accounts.KindOf(err) != accounts.KindInvalid {
		t.Fatalf("tipo inválido: %v", err)
	}
	// Paginación.
	for i := 0; i < accounts.AdminPageSize; i++ {
		if _, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "u" + strings.Repeat("x", 1) + string(rune('a'+i/26)) + string(rune('a'+i%26)), DisplayName: "Relleno"}); err != nil {
			t.Fatal(err)
		}
	}
	p0, more, err := e.svc.AdminAccounts(ctx, e.caller(e.admin), accounts.AccountFilter{}, 0)
	if err != nil || len(p0) != accounts.AdminPageSize || !more {
		t.Fatalf("página 0: %d más=%v %v", len(p0), more, err)
	}
	p1, more, _ := e.svc.AdminAccounts(ctx, e.caller(e.admin), accounts.AccountFilter{}, 1)
	if len(p1) != 56-accounts.AdminPageSize || more || p1[0].Handle <= p0[len(p0)-1].Handle {
		t.Fatalf("página 1: %d más=%v", len(p1), more)
	}
	// Organizaciones y miembros.
	orgs, err := e.svc.AdminOrgs(ctx, e.caller(e.admin), "")
	if err != nil || len(orgs) != 1 || orgs[0].Members != 5 || orgs[0].Projects != 1 || orgs[0].Owners != "admin, dueno" {
		t.Fatalf("organizaciones: %+v %v", orgs, err)
	}
	if got, _ := e.svc.AdminOrgs(ctx, e.caller(e.admin), "zzz"); len(got) != 0 {
		t.Fatalf("búsqueda sin resultados: %v", got)
	}
	org, members, err := e.svc.AdminOrg(ctx, e.caller(e.admin), "acme")
	if err != nil || org.Slug != "acme" || len(members) != 5 {
		t.Fatalf("miembros: %d %v", len(members), err)
	}
	if _, _, err := e.svc.AdminOrg(ctx, e.caller(e.admin), "no-existe"); accounts.KindOf(err) != accounts.KindNotFound {
		t.Fatalf("organización inexistente: %v", err)
	}
}

func TestAdministracionDesactivarYReactivar(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.seedSessionAndToken(t, e.maint)
	e.seedSessionAndToken(t, e.reader)

	// No puede desactivarse a sí mismo.
	_, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), "admin", true)
	wantKind(t, err, accounts.KindInvalid, "el administrador no se desactiva a sí mismo")
	if u, _ := e.q.GetUser(ctx, e.admin.ID); u.DisabledAt.Valid {
		t.Fatal("se desactivó a sí mismo")
	}
	_, err = e.svc.AdminSetDisabled(ctx, e.caller(e.admin), "no-existe", true)
	wantKind(t, err, accounts.KindNotFound, "cuenta inexistente")

	u, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), "mante", true)
	if err != nil || !u.DisabledAt.Valid {
		t.Fatalf("desactivar: %v %v", u.DisabledAt, err)
	}
	if n := e.countOf(t, `SELECT count(*) FROM sessions WHERE user_id = $1`, e.maint.ID); n != 0 {
		t.Fatalf("sesiones que quedan: %d", n)
	}
	if n := e.countOf(t, `SELECT count(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL`, e.maint.ID); n != 0 {
		t.Fatalf("tokens vigentes que quedan: %d", n)
	}
	// Las de otra cuenta no se tocan.
	if e.countOf(t, `SELECT count(*) FROM sessions WHERE user_id = $1`, e.reader.ID) != 1 || e.countOf(t, `SELECT count(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL`, e.reader.ID) != 1 {
		t.Fatal("se tocó a otra cuenta")
	}
	// La cuenta desactivada ya no puede actuar: su Actor sale desactivado.
	got, _ := e.q.GetUser(ctx, e.maint.ID)
	if !authz.ActorOf(got).Disabled {
		t.Fatal("el actor debe salir desactivado")
	}
	_, err = e.svc.AdminSetDisabled(ctx, e.caller(e.admin), "mante", true)
	wantKind(t, err, accounts.KindConflict, "ya desactivada")

	ev := e.search(t, e.admin, nil, accounts.AuditFilter{Action: audit.UserDisabled})
	if len(ev) != 1 || ev[0].ActorHandle != "admin" || ev[0].ResourceID != "mante" || !strings.Contains(string(ev[0].Detail), `"tokens_revocados":1`) || !strings.Contains(string(ev[0].Detail), `"sesiones_cerradas":1`) {
		t.Fatalf("evento de desactivación: %+v", ev)
	}

	if _, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), "mante", false); err != nil {
		t.Fatalf("reactivar: %v", err)
	}
	got, _ = e.q.GetUser(ctx, e.maint.ID)
	if got.DisabledAt.Valid {
		t.Fatal("sigue desactivada")
	}
	// Reactivar no devuelve los tokens revocados.
	if n := e.countOf(t, `SELECT count(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL`, e.maint.ID); n != 0 {
		t.Fatalf("los tokens revocados siguen revocados: %d", n)
	}
	_, err = e.svc.AdminSetDisabled(ctx, e.caller(e.admin), "mante", false)
	wantKind(t, err, accounts.KindConflict, "ya activa")
	if ev := e.search(t, e.admin, nil, accounts.AuditFilter{Action: audit.UserEnabled}); len(ev) != 1 {
		t.Fatalf("evento de reactivación: %d", len(ev))
	}
}

func TestAdministracionCargoDeAdministrador(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ag, err := e.svc.CreateAgent(ctx, e.caller(e.owner), accounts.AgentInput{Handle: "robot", DisplayName: "Robot", Org: &e.org, OrgRole: authz.RoleReader})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AdminSetInstanceAdmin(ctx, e.caller(e.admin), ag.Handle, true)
	wantKind(t, err, accounts.KindInvalid, "un agente no administra la instalación")

	// Último administrador protegido: no puede quitarse el cargo mientras sea el único.
	_, err = e.svc.AdminSetInstanceAdmin(ctx, e.caller(e.admin), "admin", false)
	wantKind(t, err, accounts.KindConflict, "el último administrador no deja el cargo")
	if u, _ := e.q.GetUser(ctx, e.admin.ID); !u.IsInstanceAdmin {
		t.Fatal("la instalación se quedó sin administrador")
	}
	// Una cuenta desactivada no recibe el cargo.
	if _, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), "lector", true); err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.AdminSetInstanceAdmin(ctx, e.caller(e.admin), "lector", true)
	wantKind(t, err, accounts.KindInvalid, "cuenta desactivada")

	// Con un segundo administrador, el primero sí puede dejar el cargo.
	u, err := e.svc.AdminSetInstanceAdmin(ctx, e.caller(e.admin), "mante", true)
	if err != nil || !u.IsInstanceAdmin {
		t.Fatalf("dar el cargo: %v", err)
	}
	e.maint, _ = e.q.GetUser(ctx, e.maint.ID)
	if _, err := e.svc.AdminOverview(ctx, e.caller(e.maint)); err != nil {
		t.Fatalf("el nuevo administrador ya administra: %v", err)
	}
	_, err = e.svc.AdminSetInstanceAdmin(ctx, e.caller(e.admin), "mante", true)
	wantKind(t, err, accounts.KindConflict, "ya lo es")
	if _, err := e.svc.AdminSetInstanceAdmin(ctx, e.caller(e.maint), "admin", false); err != nil {
		t.Fatalf("quitar el cargo con otro administrador en pie: %v", err)
	}
	// Ahora «mante» es el último.
	e.admin, _ = e.q.GetUser(ctx, e.admin.ID)
	if _, err := e.svc.AdminOverview(ctx, e.caller(e.admin)); accounts.KindOf(err) != accounts.KindForbidden {
		t.Fatalf("el ex administrador ya no administra: %v", err)
	}
	_, err = e.svc.AdminSetInstanceAdmin(ctx, e.caller(e.maint), "mante", false)
	wantKind(t, err, accounts.KindConflict, "el único que queda")
	for _, a := range []string{audit.InstanceAdminGranted, audit.InstanceAdminRevoked} {
		if ev := e.search(t, e.maint, nil, accounts.AuditFilter{Action: a}); len(ev) != 1 {
			t.Errorf("evento %s: %d", a, len(ev))
		}
	}
}

func TestAdministracionRotarClaves(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	kid, err := e.svc.AdminRotateKeys(ctx, e.caller(e.admin), func(context.Context) (string, error) { return "kid-nueva", nil })
	if err != nil || kid != "kid-nueva" {
		t.Fatalf("rotar: %q %v", kid, err)
	}
	ev := e.search(t, e.admin, nil, accounts.AuditFilter{Action: audit.SigningKeyRotated})
	if len(ev) != 1 || ev[0].ResourceID != "kid-nueva" || ev[0].Result != audit.OK || ev[0].ActorHandle != "admin" {
		t.Fatalf("evento: %+v", ev)
	}
	// Si la rotación falla, se anota el error y se devuelve.
	boom := errors.New("sin clave maestra")
	if _, err := e.svc.AdminRotateKeys(ctx, e.caller(e.admin), func(context.Context) (string, error) { return "", boom }); !errors.Is(err, boom) {
		t.Fatalf("error de la rotación: %v", err)
	}
	if ev := e.search(t, e.admin, nil, accounts.AuditFilter{Action: audit.SigningKeyRotated, Result: audit.Failed}); len(ev) != 1 {
		t.Fatalf("la rotación fallida queda anotada: %d", len(ev))
	}
}
