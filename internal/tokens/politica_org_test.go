package tokens_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Lo emitido antes de encender la política se ve, se corta solo en esa organización y no vuelve al rotar.
func TestTokensDeAgenteQueNoCumplenSeCortanSoloEnEsaOrganizacion(t *testing.T) {
	e, casa, other, theirs := agenteEnDos(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.person.ID, Role: "owner"}))
	_, mailErr := e.pool.Exec(ctx, "UPDATE users SET email = 'emisor@taller.test' WHERE id = $1", e.other.ID)
	must(mailErr)
	fuera, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "fuera", DisplayName: "fuera", ResponsibleOrgID: &other.ID})
	must(err)
	role := func(org, project, user uuid.UUID) {
		t.Helper()
		must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org, ProjectID: project, UserID: &user, Role: "contributor"}))
	}
	role(e.org.ID, e.priv.ID, casa.ID)
	role(e.org.ID, e.priv.ID, fuera.ID)
	role(e.org.ID, e.priv.ID, e.other.ID)
	role(other.ID, theirs.ID, fuera.ID)

	emit := func(by, agent store.User, name string, projects ...uuid.UUID) (string, store.ApiToken) {
		t.Helper()
		raw, tok, err := e.tok.Create(ctx, e.caller(by), tokens.CreateInput{Owner: agent, Name: name, Permissions: []authz.Action{authz.ProjectRead}, ProjectIDs: projects})
		must(err)
		return raw, tok
	}
	rawCasaTodo, _ := emit(e.other, casa, "casa-todo")
	_, casaLista := emit(e.other, casa, "casa-lista", e.priv.ID)
	rawFueraTodo, fueraTodo := emit(e.other, fuera, "fuera-todo")
	rawFueraMixto, fueraMixto := emit(e.other, fuera, "fuera-mixto", theirs.ID, e.priv.ID)

	reads := func(raw string, p store.Project) bool {
		t.Helper()
		pr, err := e.tok.Authenticate(ctx, raw, "198.51.100.4")
		must(err)
		return e.az.Can(ctx, pr.Actor, authz.ProjectRead, authz.ProjectRes(p))
	}
	list := func() []tokens.OrgAgentToken {
		t.Helper()
		out, err := e.tok.OrgNonCompliant(ctx, e.caller(e.person), e.org)
		must(err)
		return out
	}
	if got := list(); len(got) != 0 {
		t.Fatalf("sin ninguna política no hay nada que no cumpla: %+v", got)
	}
	_, err = e.pool.Exec(ctx, "UPDATE organizations SET require_sso = true WHERE id = $1", e.org.ID)
	must(err)
	rawDespues, _ := emit(e.other, casa, "despues") // emitido con la política encendida: no sale y entra

	got := list()
	if len(got) != 4 {
		t.Fatalf("los cuatro de antes: %+v", got)
	}
	for _, x := range got {
		if !x.BeforeSSO || x.BeforeStrongAuth {
			t.Errorf("motivo de %s: %+v", x.Agent, x)
		}
		if own := x.Agent == "casa"; x.Own != own || (x.Name != "") != own {
			t.Errorf("de un agente de fuera no se enseña el nombre del token: %+v", x)
		}
	}
	if reads(rawFueraMixto, e.priv) || !reads(rawFueraMixto, theirs) || !reads(rawDespues, e.priv) {
		t.Fatal("con la política encendida lo anterior ya no entra aquí, sin que nadie lo corte; lo nuevo y la otra organización sí")
	}

	_, err = e.tok.CutFromOrg(ctx, e.caller(e.other), e.org, uuid.Nil)
	kind(t, err, accounts.KindForbidden, "quien no es dueño")

	n, err := e.tok.CutFromOrg(ctx, e.caller(e.person), e.org, fueraMixto.ID)
	must(err)
	if n != 1 || reads(rawFueraMixto, e.priv) || !reads(rawFueraMixto, theirs) {
		t.Fatalf("cortar uno deja el resto y lo de la otra organización (cortados %d)", n)
	}
	trimmed, err := e.q.GetToken(ctx, fueraMixto.ID)
	must(err)
	if trimmed.RevokedAt.Valid || !slices.Equal(trimmed.ProjectIds, []uuid.UUID{theirs.ID}) {
		t.Fatalf("la lista pierde lo de la organización y el token sigue vivo: %+v", trimmed)
	}
	_, err = e.tok.CutFromOrg(ctx, e.caller(e.person), e.org, fueraMixto.ID)
	kind(t, err, accounts.KindNotFound, "cortar dos veces")

	n, err = e.tok.CutFromOrg(ctx, e.caller(e.person), e.org, uuid.Nil)
	must(err)
	if n != 3 || len(list()) != 0 {
		t.Fatalf("cortar todos: %d, quedan %d", n, len(list()))
	}
	if reads(rawCasaTodo, e.priv) || reads(rawFueraTodo, e.priv) || !reads(rawFueraTodo, theirs) {
		t.Fatal("sin lista: no entra aquí y sigue entrando en la otra")
	}
	only, err := e.q.GetToken(ctx, casaLista.ID)
	must(err)
	if !only.RevokedAt.Valid {
		t.Fatal("con lista solo de esta organización, se queda sin alcance y se revoca")
	}

	// Definitivo: rotar no lo devuelve, ni apagar la política.
	rotated, _, err := e.tok.Rotate(ctx, e.caller(e.other), fueraTodo.ID, 0)
	must(err)
	_, err = e.pool.Exec(ctx, "UPDATE organizations SET require_sso = false WHERE id = $1", e.org.ID)
	must(err)
	if reads(rotated, e.priv) || reads(rawFueraTodo, e.priv) || !reads(rotated, theirs) {
		t.Fatal("el rotado hereda el recorte")
	}

	var audited int
	must(e.pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE org_id = $1 AND action = 'token.org_access.removed'", e.org.ID).Scan(&audited))
	if audited != 4 {
		t.Fatalf("una línea por token: %d", audited)
	}
	var mails int // uno por corte a quien emitió, no uno por token
	must(e.pool.QueryRow(ctx, "SELECT count(*) FROM security_mails WHERE user_id = $1 AND subject LIKE 'un acceso de agente%'", e.other.ID).Scan(&mails))
	if mails != 2 {
		t.Fatalf("avisos a quien emitió: %d", mails)
	}
}

// Con dos pasos exigidos: salen los de antes, los de quien no tiene factor y los del agente que entra después de emitido.
func TestTokensDeAgenteQueNoCumplenDosPasos(t *testing.T) {
	e, _, other, theirs := agenteEnDos(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.person.ID, Role: "owner"}))
	_, err := e.pool.Exec(ctx, "UPDATE organizations SET require_strong_auth = true WHERE id = $1", e.org.ID)
	must(err)
	fuera, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "fuera", DisplayName: "fuera", ResponsibleOrgID: &other.ID})
	must(err)
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: other.ID, ProjectID: theirs.ID, UserID: &fuera.ID, Role: "contributor"}))
	// beto es de otra y allí no se exige nada; en esta es miembro sin factor, así que su lista no puede nombrarla.
	_, _, err = e.tok.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: fuera, Name: "todo", Permissions: []authz.Action{authz.ProjectRead}})
	must(err)
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: fuera.ID, Role: "contributor"}))

	got, err := e.tok.OrgNonCompliant(ctx, e.caller(e.person), e.org)
	must(err)
	if len(got) != 1 || got[0].Agent != "fuera" || !got[0].BeforeStrongAuth || !got[0].IssuerWithoutFactor || got[0].Issuer != e.other.Handle || got[0].Own {
		t.Fatalf("el de un agente que entró después de emitido: %+v", got)
	}
}

// Cada clase de acceso abierto de un agente de organización —token, autorización OAuth y sesión de jig— deja de entrar cuando
// la organización enciende una política, y el corte de quien es dueño las alcanza a todas.
func TestLoAbiertoDeUnAgenteSeCierraConLasReglasDeLaOrganizacion(t *testing.T) {
	e, casa, _, _ := agenteEnDos(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.person.ID, Role: "owner"}))
	_, err := e.pool.Exec(ctx, "UPDATE users SET email = 'emisor@taller.test' WHERE id = $1", e.other.ID)
	must(err)
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &casa.ID, Role: "contributor"}))
	// Para emitirle un token, beto tiene que llegar a donde llega el agente.
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.priv.ID, UserID: &e.other.ID, Role: "contributor"}))

	// open deja una autorización aprobada por beto, con su token de acceso; machine no vacío: es una sesión de jig.
	n := 0
	open := func(machine string) (grant, access uuid.UUID) {
		t.Helper()
		n++
		must(e.pool.QueryRow(ctx, `INSERT INTO oauth_grants (app_id, user_id, scopes, approved_by, machine)
			SELECT id, $1, '{project.read}', $2, $3 FROM oauth_apps WHERE client_id = 'jighub-terminal' RETURNING id`,
			casa.ID, e.other.ID, machine).Scan(&grant))
		must(e.pool.QueryRow(ctx, `INSERT INTO oauth_tokens (grant_id, kind, token_hash, scopes, expires_at)
			VALUES ($1, 'access', $2, '{project.read}', now() + interval '1 hour') RETURNING id`,
			grant, []byte{byte(n)}).Scan(&access))
		return grant, access
	}
	_, token, err := e.tok.Create(ctx, e.caller(e.other), tokens.CreateInput{Owner: casa, Name: "ci", Permissions: []authz.Action{authz.ProjectRead}})
	must(err)
	_, oauth := open("")
	var ci uuid.UUID
	must(e.pool.QueryRow(ctx, `INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		VALUES ($1, 'despliegue', 'https://ci.example.test', 'jighub', '{"sub":"repo"}', $2, '{project.read}', $3) RETURNING id`,
		e.org.ID, casa.ID, e.other.ID).Scan(&ci))
	jigGrant, jigAccess := open("portatil")

	enters := func(id uuid.UUID) bool {
		t.Helper()
		actor := authz.ActorOf(casa).WithToken(authz.TokenScope{ID: id, Permissions: map[authz.Action]bool{authz.ProjectRead: true}})
		return e.az.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(e.priv))
	}
	// La sesión de jig se pregunta por su autorización (canje hacia jigd) y por su token de acceso (API).
	before := map[string]uuid.UUID{"token": token.ID, "autorización OAuth": oauth, "sesión de jig": jigGrant, "token de acceso de jig": jigAccess, "política de CI": ci}
	for what, id := range before {
		if !enters(id) {
			t.Fatalf("sin políticas entra: %s", what)
		}
	}
	_, err = e.pool.Exec(ctx, "UPDATE organizations SET require_sso = true WHERE id = $1", e.org.ID)
	must(err)
	for what, id := range before {
		if enters(id) {
			t.Fatalf("lo abierto antes de la política no puede seguir entrando: %s", what)
		}
		actor := authz.ActorOf(casa).WithToken(authz.TokenScope{ID: id})
		why, err := e.az.Shuts(ctx, actor, e.org.ID)
		must(err)
		if why != authz.TokenCutReason {
			t.Fatalf("se le dice por qué no entra: %s: %q", what, why)
		}
	}
	_, after := open("torre")
	if !enters(after) {
		t.Fatal("lo aprobado con la política encendida entra")
	}

	list, err := e.tok.OrgNonCompliant(ctx, e.caller(e.person), e.org)
	must(err)
	sessions := 0
	for _, x := range list {
		if x.Session {
			sessions++
		}
	}
	if len(list) != 4 || sessions != 2 {
		t.Fatalf("el token, las dos autorizaciones y la política de CI de antes: %+v", list)
	}
	cut, err := e.tok.CutFromOrg(ctx, e.caller(e.person), e.org, uuid.Nil)
	must(err)
	if cut != 4 {
		t.Fatalf("cortados: %d", cut)
	}
	_, err = e.pool.Exec(ctx, "UPDATE organizations SET require_sso = false WHERE id = $1", e.org.ID)
	must(err)
	for what, id := range before {
		if enters(id) {
			t.Fatalf("el corte no se deshace al apagar la política: %s", what)
		}
	}
	if !enters(after) {
		t.Fatal("lo que sí cumplía no se cortó")
	}
	var mails int
	must(e.pool.QueryRow(ctx, "SELECT count(*) FROM security_mails WHERE user_id = $1 AND subject LIKE 'un acceso de agente%'", e.other.ID).Scan(&mails))
	if mails != 1 {
		t.Fatalf("avisos a quien emitió o aprobó: %d", mails)
	}
}
