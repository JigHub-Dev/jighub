package authz_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func (w *world) grant(t *testing.T, p store.Project, u store.User, role string) {
	t.Helper()
	if err := w.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
		t.Fatal(err)
	}
}

func (w *world) disable(t *testing.T, u store.User) {
	t.Helper()
	at := pgtype.Timestamptz{Time: u.CreatedAt.Time, Valid: true}
	if err := w.q.SetUserDisabled(context.Background(), store.SetUserDisabledParams{ID: u.ID, DisabledAt: at}); err != nil {
		t.Fatal(err)
	}
}

// sees dice si el proyecto sale en la lista del actor.
func (w *world) sees(t *testing.T, actor authz.Actor, p store.Project) bool {
	t.Helper()
	all, err := w.az.VisibleProjects(context.Background(), actor)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all {
		if x.ID == p.ID {
			return true
		}
	}
	return false
}

// Ataque: el agente con un rol propio en un privado sigue valiendo cuando a su responsable la sacan. Por el camino real de
// salida; y aunque luego alguien le devolviera un rol al agente (un token olvidado), sigue sin valer.
func TestAgenteDeQuienFueSacadaNoEntra(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.grant(t, w.priv, w.contrib, "contributor")
	w.grant(t, w.priv, w.agentOfContrib, "contributor")
	bot := authz.ActorOf(w.agentOfContrib)
	if !w.az.Can(ctx, bot, authz.ProjectLand, authz.ProjectRes(w.priv)) {
		t.Fatal("con su responsable dentro el agente entra cambios")
	}
	gone := func(when string) {
		t.Helper()
		for _, act := range []authz.Action{authz.ProjectRead, authz.ProjectLand} {
			if w.az.Can(ctx, bot, act, authz.ProjectRes(w.priv)) {
				t.Errorf("%s: el agente puede %s en el privado", when, act)
			}
		}
		if w.sees(t, bot, w.priv) || w.sees(t, bot, w.internal) {
			t.Errorf("%s: el agente lista lo que su responsable ya no ve", when)
		}
		if w.az.Member(ctx, bot, authz.ProjectRes(w.priv)) {
			t.Errorf("%s: el agente cuenta como miembro", when)
		}
	}

	acc := accounts.New(w.pool, w.az)
	if err := acc.RemoveMember(ctx, accounts.Caller{Actor: authz.ActorOf(w.owner)}, w.org, w.contrib.ID); err != nil {
		t.Fatal(err)
	}
	gone("sacada")
	roles, err := w.q.ListProjectRoles(ctx, w.priv.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range roles {
		if r.UserID != nil && (*r.UserID == w.contrib.ID || *r.UserID == w.agentOfContrib.ID) {
			t.Errorf("salir deja un acceso directo: %+v", r)
		}
	}
	w.grant(t, w.priv, w.agentOfContrib, "contributor")
	gone("con un rol devuelto al agente")
}

func TestAgenteNuncaMasRolQueSuResponsable(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.grant(t, w.priv, w.contrib, "reader")
	w.grant(t, w.priv, w.agentOfContrib, "maintainer")
	bot := authz.ActorOf(w.agentOfContrib)
	role, err := w.az.ProjectRole(ctx, bot, authz.ProjectRes(w.priv))
	if err != nil || role != authz.RoleReader {
		t.Fatalf("rol del agente = %q (%v), se esperaba reader", role, err)
	}
	if w.az.Can(ctx, bot, authz.ProjectLand, authz.ProjectRes(w.priv)) {
		t.Error("el agente entra cambios donde su responsable solo lee")
	}
	// En la organización tampoco: ella es contributor, al agente le dieron maintainer.
	if err := w.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: w.org.ID, UserID: w.agentOfContrib.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	if w.az.Can(ctx, bot, authz.OrgProjectCreate, authz.OrgRes(w.org.ID)) {
		t.Error("el agente crea proyectos y su responsable no puede")
	}
}

func TestAgenteDeCuentaDesactivadaNoPuedeNada(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	w.grant(t, w.priv, w.contrib, "contributor")
	w.grant(t, w.priv, w.agentOfContrib, "contributor")
	bot := authz.ActorOf(w.agentOfContrib)
	w.disable(t, w.contrib)
	for _, p := range []store.Project{w.priv, w.internal, w.pub} {
		if w.az.Can(ctx, bot, authz.ProjectRead, authz.ProjectRes(p)) || w.sees(t, bot, p) {
			t.Errorf("el agente de una cuenta desactivada lee %s", p.Slug)
		}
	}
	if ok, err := w.az.Usable(ctx, bot); err != nil || ok {
		t.Errorf("Usable = %v, %v", ok, err)
	}
}

// Ataque: quien mantiene se guarda el token de un agente de la organización y se va (o baja de rol).
func TestTokenDeAgenteDeOrganizacionMuereConQuienLoEmitio(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	with := func(issuer uuid.UUID) authz.Actor {
		return authz.ActorOf(w.agentOfOrg).WithToken(authz.TokenScope{
			Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}, Issuer: &issuer})
	}
	land := func(issuer uuid.UUID) bool {
		return w.az.Can(ctx, with(issuer), authz.ProjectLand, authz.ProjectRes(w.internal))
	}
	if !land(w.maint.ID) {
		t.Fatal("el token que emitió una mantenedora vale")
	}
	if land(w.contrib.ID) {
		t.Error("vale un token emitido por quien no puede administrar el agente")
	}
	if land(uuid.Nil) {
		t.Error("vale un token que ya no se sabe quién emitió")
	}
	if err := w.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: w.org.ID, UserID: w.maint.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if land(w.maint.ID) || w.sees(t, with(w.maint.ID), w.internal) {
		t.Error("el token sigue valiendo tras bajar de rol a quien lo emitió")
	}
	if _, err := w.q.RemoveOrgMember(ctx, store.RemoveOrgMemberParams{OrgID: w.org.ID, UserID: w.maint.ID}); err != nil {
		t.Fatal(err)
	}
	if land(w.maint.ID) {
		t.Error("el token sigue valiendo tras sacar a quien lo emitió")
	}
}
