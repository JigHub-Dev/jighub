package accounts_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// hoard es lo que alguien se guarda antes de irse.
type hoard struct {
	who               store.User
	mine, ofOrg       store.User // su agente y uno de la organización
	token, ofOrgToken string
	grant, approved   uuid.UUID
	runner            uuid.UUID
	invitation        string
	scim              []byte
	revoked           []uuid.UUID // los runners de los que se avisó a jigd
}

func (e *env) stash(t *testing.T) *hoard {
	t.Helper()
	ctx := context.Background()
	h := &hoard{who: e.outsider}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.svc.AddMember(ctx, e.caller(e.admin), e.org, h.who.Handle, authz.RoleOwner))
	must(e.svc.AnswerOwnership(ctx, e.caller(h.who), e.org, true))
	e.svc.RunnerRevoked = func(_ context.Context, id uuid.UUID, _ string) { h.revoked = append(h.revoked, id) }

	var err error
	h.mine, err = e.svc.CreateAgent(ctx, e.caller(h.who), accounts.AgentInput{Handle: "bot-suyo"})
	must(err)
	must(e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.proj.ID, UserID: &h.mine.ID, Role: "contributor"}))
	h.ofOrg, err = e.svc.CreateAgent(ctx, e.caller(h.who), accounts.AgentInput{Handle: "bot-casa", Org: &e.org})
	must(err)

	later := pgtype.Timestamptz{Time: time.Now().Add(24 * time.Hour), Valid: true}
	// Limitado al proyecto: un token sin lista no se revoca al salir de una organización (ya no alcanza nada de ella).
	token := func(owner store.User, raw string) {
		_, err := e.q.CreateToken(ctx, store.CreateTokenParams{UserID: owner.ID, Name: raw, Prefix: "jh_agt_x", TokenHash: secret.Hash(raw), ProjectIds: []uuid.UUID{e.proj.ID},
			Permissions: []string{"project.read", "project.land"}, CreatedBy: &h.who.ID, ExpiresAt: later})
		must(err)
	}
	h.token, h.ofOrgToken = "jh_agt_suyo", "jh_agt_casa"
	token(h.mine, h.token)
	token(h.ofOrg, h.ofOrgToken)

	app, err := e.q.GetOAuthAppByClientID(ctx, "jig")
	must(err)
	machine := func(account store.User) uuid.UUID {
		g, err := e.q.CreateMachineGrant(ctx, store.CreateMachineGrantParams{AppID: app.ID, UserID: account.ID, Scopes: []string{"project.read"},
			ProjectIds: []uuid.UUID{e.proj.ID}, Jkt: "clave-" + account.Handle, ApprovedBy: &h.who.ID, Machine: "portátil"})
		must(err)
		return g.ID
	}
	h.grant, h.approved = machine(h.who), machine(h.ofOrg)
	r, err := e.q.CreateRunner(ctx, store.CreateRunnerParams{OrgID: e.org.ID, OwnerUserID: h.who.ID, Name: "suyo", Jkt: "r", PublicJwk: []byte(`{}`)})
	must(err)
	h.runner = r.ID
	h.invitation, _, err = e.svc.CreateInvitation(ctx, e.caller(h.who), e.org, authz.RoleMaintainer, "para su otra cuenta")
	must(err)
	h.scim = secret.Hash("scim-guardado")
	_, err = e.q.CreateScimToken(ctx, store.CreateScimTokenParams{OrgID: e.org.ID, Name: "idp", TokenHash: h.scim, DefaultRole: "maintainer",
		CreatedBy: &h.who.ID, CreatedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}, ExpiresAt: later})
	must(err)
	return h
}

// dead comprueba que nada de lo guardado sirve.
func (e *env) dead(t *testing.T, h *hoard) {
	t.Helper()
	ctx := context.Background()
	for _, raw := range []string{h.token, h.ofOrgToken} {
		if _, err := e.q.GetTokenByHash(ctx, secret.Hash(raw)); err == nil {
			t.Errorf("el token %s sigue vivo", raw)
		}
	}
	for _, id := range []uuid.UUID{h.grant, h.approved} {
		g, err := e.q.GetOAuthGrant(ctx, id)
		if err != nil || !g.RevokedAt.Valid {
			t.Errorf("una sesión de máquina sigue viva (%v)", err)
		}
	}
	r, err := e.q.GetRunner(ctx, h.runner)
	if err != nil || !r.RevokedAt.Valid {
		t.Errorf("el runner sigue vivo (%v)", err)
	}
	if len(h.revoked) != 1 || h.revoked[0] != h.runner {
		t.Errorf("jigd no se enteró del runner revocado: %v", h.revoked)
	}
	if _, err := e.svc.LookupInvitation(ctx, h.invitation, uuid.Nil); err == nil {
		t.Error("la invitación que emitió sigue sirviendo para volver a entrar")
	}
	if _, err := e.q.GetScimTokenByHash(ctx, store.GetScimTokenByHashParams{OrgID: e.org.ID, TokenHash: h.scim}); err == nil {
		t.Error("el token SCIM que creó sigue vivo")
	}
}

func TestSacarCortaTodoLoGuardado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	h := e.stash(t)
	if err := e.svc.RemoveMember(ctx, e.caller(e.owner), e.org, h.who.ID); err != nil {
		t.Fatal(err)
	}
	e.dead(t, h)
	roles, err := e.q.RolesOfUserOnProject(ctx, store.RolesOfUserOnProjectParams{ProjectID: e.proj.ID, UserID: &h.mine.ID})
	if err != nil || len(roles) != 0 {
		t.Errorf("su agente conserva el acceso al proyecto: %v %v", roles, err)
	}
}

func TestDesactivarYReactivarNoDevuelveNada(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	h := e.stash(t)
	for _, off := range []bool{true, false} {
		if _, err := e.svc.AdminSetDisabled(ctx, e.caller(e.admin), h.who.Handle, off); err != nil {
			t.Fatal(err)
		}
	}
	e.dead(t, h)
}

func TestBajarDeDuenaAnulaSusInvitacionesYSCIM(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	h := e.stash(t)
	if err := e.svc.SetMemberRole(ctx, e.caller(e.owner), e.org, h.who.ID, authz.RoleContributor); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.LookupInvitation(ctx, h.invitation, uuid.Nil); err == nil {
		t.Error("la invitación de quien ya no es dueña sigue sirviendo")
	}
	if _, err := e.q.GetScimTokenByHash(ctx, store.GetScimTokenByHashParams{OrgID: e.org.ID, TokenHash: h.scim}); err == nil {
		t.Error("el token SCIM de quien ya no es dueña sigue sirviendo")
	}
}

// Ataque: la suspendida tenía un agente en su propia organización y su token.
func TestSuspenderCierraLosAgentesDeSusOrganizaciones(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	who := e.outsider
	own, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "solo-suya", Name: "Solo suya"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: own.ID, UserID: who.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-propio", DisplayName: "Bot", ResponsibleOrgID: &own.ID})
	if err != nil {
		t.Fatal(err)
	}
	raw := "jh_agt_propio"
	if _, err := e.q.CreateToken(ctx, store.CreateTokenParams{UserID: bot.ID, Name: "t", Prefix: "jh_agt_x", TokenHash: secret.Hash(raw),
		Permissions: []string{"project.read"}, CreatedBy: &who.ID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Suspend(ctx, e.caller(e.admin), who.Handle, "abuso"); err != nil {
		t.Fatal(err)
	}
	if u, err := e.q.GetUser(ctx, bot.ID); err != nil || !u.DisabledAt.Valid {
		t.Errorf("el agente de su organización sigue activo (%v)", err)
	}
	if _, err := e.q.GetTokenByHash(ctx, secret.Hash(raw)); err == nil {
		t.Error("el token del agente sigue vivo")
	}
	if _, err := e.svc.Unsuspend(ctx, e.caller(e.admin), who.Handle); err != nil {
		t.Fatal(err)
	}
	if u, err := e.q.GetUser(ctx, bot.ID); err != nil || u.DisabledAt.Valid {
		t.Errorf("levantar no reactivó al agente (%v)", err)
	}
}

// Ataque: baja de rol, guarda el token del agente de la organización y espera a que se lo devuelvan.
func TestDevolverElRolNoReviveLoRevocado(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	h := e.stash(t)
	for _, role := range []authz.Role{authz.RoleContributor, authz.RoleOwner} {
		if err := e.svc.SetMemberRole(ctx, e.caller(e.owner), e.org, h.who.ID, role); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.AnswerOwnership(ctx, e.caller(h.who), e.org, true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.GetTokenByHash(ctx, secret.Hash(h.ofOrgToken)); err == nil {
		t.Error("el token del agente de la organización revivió")
	}
	if g, err := e.q.GetOAuthGrant(ctx, h.approved); err != nil || !g.RevokedAt.Valid {
		t.Errorf("la sesión de máquina que aprobó revivió (%v)", err)
	}
	if _, err := e.svc.LookupInvitation(ctx, h.invitation, uuid.Nil); err == nil {
		t.Error("su invitación revivió")
	}
	if _, err := e.q.GetScimTokenByHash(ctx, store.GetScimTokenByHashParams{OrgID: e.org.ID, TokenHash: h.scim}); err == nil {
		t.Error("su token SCIM revivió")
	}
}
