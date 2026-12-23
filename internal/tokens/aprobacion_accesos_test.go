package tokens_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/runners"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// aprobacion es acme con su dueña (olga), un miembro (ana), un agente suyo (casa) y otra organización, que no exige nada y en
// la que ana y casa también trabajan.
type aprobacion struct {
	*env
	owner, casa store.User
	otra        store.Organization
	theirs      store.Project
	app         uuid.UUID // una aplicación de fuera
	n           byte
}

func conAprobacion(t *testing.T) *aprobacion {
	t.Helper()
	e, casa, other, theirs := agenteEnDos(t)
	a := &aprobacion{env: e, casa: casa, otra: other, theirs: theirs}
	ctx := context.Background()
	var err error
	a.owner, err = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "olga", DisplayName: "olga"})
	a.must(t, err)
	a.must(t, e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: a.owner.ID, Role: "owner"}))
	a.must(t, e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &casa.ID, Role: "contributor"}))
	a.must(t, e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: other.ID, ProjectID: theirs.ID, UserID: &e.person.ID, Role: "contributor"}))
	_, err = e.pool.Exec(ctx, "UPDATE users SET email = handle || '@taller.test' WHERE id = ANY($1)", []uuid.UUID{a.owner.ID, e.person.ID})
	a.must(t, err)
	a.must(t, e.pool.QueryRow(ctx, `INSERT INTO oauth_apps (client_id, name, dynamic, confidential, redirect_uris, scopes)
		VALUES ('app-de-fuera', 'De fuera', true, false, '{http://127.0.0.1/cb}', '{project.read}') RETURNING id`).Scan(&a.app))
	return a
}

func (a *aprobacion) must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// grant deja una autorización con su token de acceso. approver nil: una aplicación que autorizó la propia persona; machine
// vacío y approver puesto no se da. client vacío: la aplicación de fuera.
func (a *aprobacion) grant(t *testing.T, client string, user uuid.UUID, approver *uuid.UUID, machine string, runner *uuid.UUID) (grant, access uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	app := a.app
	if client != "" {
		a.must(t, a.pool.QueryRow(ctx, "SELECT id FROM oauth_apps WHERE client_id = $1", client).Scan(&app))
	}
	a.must(t, a.pool.QueryRow(ctx, `INSERT INTO oauth_grants (app_id, user_id, scopes, approved_by, machine, runner_id)
		VALUES ($1, $2, '{project.read}', $3, $4, $5) RETURNING id`, app, user, approver, machine, runner).Scan(&grant))
	a.n++
	a.must(t, a.pool.QueryRow(ctx, `INSERT INTO oauth_tokens (grant_id, kind, token_hash, scopes, expires_at)
		VALUES ($1, 'access', $2, '{project.read}', now() + interval '1 hour') RETURNING id`, grant, []byte{a.n}).Scan(&access))
	return grant, access
}

func (a *aprobacion) policy(t *testing.T, name string, by uuid.UUID) (id uuid.UUID) {
	t.Helper()
	a.must(t, a.pool.QueryRow(context.Background(), `INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		VALUES ($1, $2, 'https://ci.example.test', 'jighub', '{"sub":"repo"}', $3, '{project.read,project.land}', $4) RETURNING id`,
		a.org.ID, name, a.casa.ID, by).Scan(&id))
	return id
}

func (a *aprobacion) actor(u store.User, id uuid.UUID) authz.Actor {
	return authz.ActorOf(u).WithToken(authz.TokenScope{ID: id, Permissions: map[authz.Action]bool{
		authz.ProjectRead: true, authz.ProjectLand: true, authz.UserRead: true}})
}

func (a *aprobacion) enters(u store.User, id uuid.UUID, p store.Project) bool {
	return a.az.Can(context.Background(), a.actor(u, id), authz.ProjectRead, authz.ProjectRes(p))
}

// acceso es uno de los que se prueban: id es con el que actúa y listed el que sale en la lista de la dueña.
type acceso struct {
	what       string
	user       store.User
	id, listed uuid.UUID
}

// accesos abre uno de cada clase; suffix distingue las políticas.
func (a *aprobacion) accesos(t *testing.T, suffix string) []acceso {
	t.Helper()
	_, tok, err := a.tok.Create(context.Background(), a.caller(a.person), tokens.CreateInput{Owner: a.person, Name: "t" + suffix, Permissions: []authz.Action{authz.ProjectRead}})
	a.must(t, err)
	app, appAccess := a.grant(t, "", a.person.ID, nil, "", nil)
	jh, jhAccess := a.grant(t, "jighub-terminal", a.person.ID, &a.person.ID, "portatil"+suffix, nil)
	jig, _ := a.grant(t, "jighub-terminal", a.casa.ID, &a.other.ID, "torre"+suffix, nil)
	ci := a.policy(t, "despliegue"+suffix, a.other.ID)
	return []acceso{
		{"token", a.person, tok.ID, tok.ID},
		{"autorización de aplicación", a.person, app, app},
		{"token de acceso de la aplicación", a.person, appAccess, app},
		{"sesión de jh", a.person, jh, jh},
		{"token de acceso de jh", a.person, jhAccess, jh},
		{"sesión de jig de un agente", a.casa, jig, jig},
		{"política de CI", a.casa, ci, ci},
	}
}

func TestLaAprobacionCubreSesionesAplicacionesYPoliticasDeCI(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	before := a.accesos(t, "-antes")
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))

	for _, x := range before {
		if !a.enters(x.user, x.id, a.priv) {
			t.Fatalf("lo que ya tenía acceso sigue entrando: %s", x.what)
		}
	}
	after := a.accesos(t, "-despues")
	for _, x := range after {
		if a.enters(x.user, x.id, a.priv) {
			t.Fatalf("lo nuevo no entra sin aprobar: %s", x.what)
		}
		why, err := a.az.Shuts(ctx, a.actor(x.user, x.id), a.org.ID)
		a.must(t, err)
		if why != authz.TokenCutReason {
			t.Fatalf("se dice por qué no entra: %s: %q", x.what, why)
		}
		if x.what != "política de CI" && !a.enters(x.user, x.id, a.theirs) {
			t.Fatalf("la otra organización no se ve afectada: %s", x.what)
		}
		if x.user.ID == a.person.ID && !a.az.Can(ctx, a.actor(x.user, x.id), authz.UserRead, authz.UserRes(a.person.ID)) {
			t.Fatalf("la cuenta propia no se cierra: %s", x.what)
		}
	}

	// Lo de una dueña no espera.
	_, mine := a.grant(t, "", a.owner.ID, nil, "", nil)
	approved, _ := a.grant(t, "jighub-terminal", a.casa.ID, &a.owner.ID, "de-olga", nil)
	policy := a.policy(t, "de-olga", a.owner.ID)
	if !a.enters(a.owner, mine, a.priv) || !a.enters(a.casa, approved, a.priv) || !a.enters(a.casa, policy, a.priv) {
		t.Fatal("lo que emite o aprueba una dueña no espera")
	}

	pending, _, err := a.tok.OrgReaching(ctx, a.caller(a.owner), a.org, tokens.OrgAccessFilter{Pending: true})
	a.must(t, err)
	waiting := map[uuid.UUID]bool{}
	for _, p := range pending {
		waiting[p.ID] = true
	}
	want := map[uuid.UUID]bool{}
	for _, x := range after {
		want[x.listed] = true
	}
	if len(waiting) != len(want) {
		t.Fatalf("pendientes: %+v", pending)
	}
	for id := range want {
		if !waiting[id] {
			t.Fatalf("falta en los pendientes: %s", id)
		}
		kind(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.person), a.org, id), accounts.KindForbidden, "un miembro no aprueba")
		kind(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.other2(t)), a.org, id), accounts.KindForbidden, "la dueña de otra organización no aprueba aquí")
		kind(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.other2(t)), a.otra, id), accounts.KindNotFound, "allí no hay nada que aprobar")
		a.must(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.owner), a.org, id))
		kind(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.owner), a.org, id), accounts.KindNotFound, "aprobar dos veces")
	}
	for _, x := range after {
		if !a.enters(x.user, x.id, a.priv) {
			t.Fatalf("aprobado entra: %s", x.what)
		}
	}
	// Aprobar no quita el poder de cortar.
	for _, x := range after {
		if x.what == "política de CI" || x.what == "autorización de aplicación" {
			a.must(t, a.tok.CutOrgAccess(ctx, a.caller(a.owner), a.org, x.listed))
			if a.enters(x.user, x.id, a.priv) {
				t.Fatalf("rechazado no entra: %s", x.what)
			}
		}
	}

	// El tope de los agentes alcanza también a sus sesiones y a CI.
	a.must(t, a.tok.SetAgentCeiling(ctx, a.caller(a.owner), a.org, authz.RoleReader))
	for _, id := range []uuid.UUID{approved, policy} {
		if a.az.Can(ctx, a.actor(a.casa, id), authz.ProjectLand, authz.ProjectRes(a.priv)) || !a.enters(a.casa, id, a.priv) {
			t.Fatal("con el tope en lector el agente lee y no entra cambios")
		}
	}
}

// other2 es la dueña de la otra organización, sin nada en esta.
func (a *aprobacion) other2(t *testing.T) store.User {
	t.Helper()
	ctx := context.Background()
	if u, err := a.q.GetUserByHandle(ctx, "berta"); err == nil {
		return u
	}
	u, err := a.q.CreateUser(ctx, store.CreateUserParams{Handle: "berta", DisplayName: "berta"})
	a.must(t, err)
	a.must(t, a.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: a.otra.ID, UserID: u.ID, Role: "owner"}))
	return u
}

// Se avisa a la dueña de una sesión y de una política que esperan; lo que no espera no manda nada.
func TestAvisoDeSesionesYPoliticasQueEsperan(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))
	session, _ := a.grant(t, "jighub-terminal", a.person.ID, &a.person.ID, "portatil", nil)
	policy := a.policy(t, "despliegue", a.other.ID)
	free := a.policy(t, "de-olga", a.owner.ID)
	for _, id := range []uuid.UUID{session, policy, free} {
		accounts.MailPendingApproval(ctx, a.q, id)
	}
	var n int
	a.must(t, a.pool.QueryRow(ctx, "SELECT count(*) FROM security_mails WHERE user_id = $1 AND subject LIKE 'un acceso espera%'", a.owner.ID).Scan(&n))
	if n != 2 {
		t.Fatalf("avisos a la dueña: %d", n)
	}
}

func TestRevivirUnaPoliticaCaducadaEsperaAprobacion(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	alive, dead := a.policy(t, "viva", a.other.ID), a.policy(t, "caducada", a.other.ID)
	set := func(id uuid.UUID, when string) {
		t.Helper()
		_, err := a.pool.Exec(ctx, "UPDATE trust_policies SET expires_at = now() + $2::text::interval WHERE id = $1", id, when)
		a.must(t, err)
	}
	set(dead, "-1 hour")
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))
	set(alive, "90 days")
	set(dead, "90 days")
	if !a.enters(a.casa, alive, a.priv) {
		t.Fatal("renovar una vigente conserva el acceso")
	}
	if a.enters(a.casa, dead, a.priv) {
		t.Fatal("revivir una caducada no entra sin aprobar")
	}
}

// La sesión de un runner sale en la lista como cualquier otra: mientras espera, su token no trae los proyectos de aquí.
func TestLaSesionDeUnRunnerEsperaAprobacion(t *testing.T) {
	a := conAprobacion(t)
	ctx := context.Background()
	a.must(t, a.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: a.org.ID, ProjectID: a.priv.ID, UserID: &a.person.ID, Role: "maintainer"}))
	var id uuid.UUID
	a.must(t, a.pool.QueryRow(ctx, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk) VALUES ($1, $2, 'torre', 'k', '{}') RETURNING id`,
		a.org.ID, a.person.ID).Scan(&id))
	_, err := a.pool.Exec(ctx, "INSERT INTO runner_projects (runner_id, project_id, org_id) VALUES ($1, $2, $3)", id, a.priv.ID, a.org.ID)
	a.must(t, err)
	before, _ := a.grant(t, "jighub-terminal", a.person.ID, &a.person.ID, "antes", &id)
	a.must(t, a.tok.SetApprovalRequired(ctx, a.caller(a.owner), a.org, true))
	after, _ := a.grant(t, "jighub-terminal", a.person.ID, &a.person.ID, "despues", &id)
	runner, err := a.q.GetRunner(ctx, id)
	a.must(t, err)
	rn := runners.New(a.pool, a.az, nil)
	scopes := func(grant uuid.UUID) int {
		t.Helper()
		out, err := rn.SessionScopes(ctx, runner, grant)
		a.must(t, err)
		return len(out)
	}
	if scopes(before) != 1 || scopes(after) != 0 {
		t.Fatalf("antes %d, después %d", scopes(before), scopes(after))
	}
	a.must(t, a.tok.ApproveOrgAccess(ctx, a.caller(a.owner), a.org, after))
	if scopes(after) != 1 {
		t.Fatal("aprobada entra")
	}
}
