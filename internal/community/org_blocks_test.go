package community_test

import (
	"errors"
	"strings"
	"testing"

	"jighub/internal/community"
	"jighub/internal/store"
)

func TestOrgBlockStopsTheAccountInEveryProjectOfTheOrg(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	other, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "docs", Name: "docs", JigdProject: "docs", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	cora, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "cora", DisplayName: "cora"})
	if err != nil {
		t.Fatal(err)
	}
	robot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "robot-beto", DisplayName: "robot-beto", ResponsibleUserID: &e.beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	acts := []community.Action{community.ActComment, community.ActPropose, community.ActDiscussion, community.ActStar}
	for _, p := range []store.Project{e.proj, other} {
		for _, act := range acts {
			if err := e.svc.Gate(e.ctx, p, e.beto, act); err != nil {
				t.Fatalf("sin bloqueo todos participan (%s): %v", act, err)
			}
		}
	}

	if err := e.svc.BlockInOrg(e.ctx, e.bot, e.org, e.beto, "spam"); err == nil {
		t.Error("un agente nunca bloquea")
	}
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, e.beto, "  "); err == nil {
		t.Error("el motivo es obligatorio: la persona lo lee")
	}
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, e.beto, strings.Repeat("x", 501)); err == nil {
		t.Error("el motivo admite 500 caracteres")
	}
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, e.bot, "no a mi agente"); !errors.Is(err, community.ErrSelf) {
		t.Errorf("no te bloqueas a ti ni a tus agentes: %v", err)
	}
	if err := e.q.AddOrgMember(e.ctx, store.AddOrgMemberParams{OrgID: e.org.ID, UserID: cora.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, cora, "no debería"); err == nil || !community.IsUser(err) {
		t.Errorf("un miembro de la organización no se bloquea: %v", err)
	}

	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, e.beto, "Spam repetido en varios proyectos."); err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{e.proj, other} {
		for _, act := range acts {
			err := e.svc.Gate(e.ctx, p, e.beto, act)
			if err == nil || !community.IsUser(err) {
				t.Fatalf("%s en %s: debía frenar con un mensaje para la persona: %v", act, p.Slug, err)
			}
			for _, want := range []string{"Acme", "Spam repetido en varios proyectos.", "UTC"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("el aviso debe decir %q: %v", want, err)
				}
			}
		}
		// El agente de la persona bloqueada queda bloqueado con ella.
		if err := e.svc.Gate(e.ctx, p, robot, community.ActComment); err == nil {
			t.Errorf("el agente de una cuenta bloqueada también queda bloqueado (%s)", p.Slug)
		}
	}
	// Lo que se hace sobre una propuesta propia tampoco: ni la persona ni su agente.
	for _, u := range []store.User{e.beto, robot} {
		if err := e.svc.CheckOrgBlock(e.ctx, e.proj, u); community.GateCode(err) != community.CodeBlockedInOrg {
			t.Errorf("el bloqueo de la organización frena lo propio de @%s: %v", u.Handle, err)
		}
	}
	if err := e.svc.CheckOrgBlock(e.ctx, e.proj, cora); err != nil {
		t.Errorf("otra cuenta sigue con lo suyo: %v", err)
	}
	if err := e.svc.Star(e.ctx, e.beto, e.proj); err == nil {
		t.Error("el bloqueo frena destacar")
	}
	if _, err := e.svc.OpenDiscussion(e.ctx, community.NewDiscussion{Project: other, Author: e.beto, Category: "general", Title: "Hola, ¿qué tal?"}); err == nil {
		t.Error("el bloqueo frena abrir discusiones")
	}
	// Quien no está bloqueado y quien mantiene siguen igual.
	if err := e.svc.Gate(e.ctx, e.proj, cora, community.ActComment); err != nil {
		t.Errorf("otra cuenta participa: %v", err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.ana, community.ActComment); err != nil {
		t.Errorf("quien mantiene participa: %v", err)
	}
	// Reportar nunca se frena.
	if _, err := e.svc.Report(e.ctx, community.ReportInput{Reporter: e.beto, Kind: "user", TargetID: e.ana.ID.String(), TargetUser: &e.ana.ID, Reason: "spam"}); err != nil {
		t.Errorf("reportar sigue abierto: %v", err)
	}
	// Quien tiene un rol en el proyecto no queda fuera.
	e.maintainAccess(e.beto)
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Errorf("quien tiene un rol participa: %v", err)
	}
	e.maintainAccess()

	b, blocked, err := e.svc.OrgBlockOf(e.ctx, e.org.ID, robot)
	if err != nil || !blocked || b.UserID != e.beto.ID || b.By != "ana" || b.Reason != "Spam repetido en varios proyectos." {
		t.Fatalf("OrgBlockOf = %+v %v %v", b, blocked, err)
	}
	// Bloquear de nuevo cambia el motivo y no duplica.
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, robot, "Sigue con el spam."); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.OrgBlocks(e.ctx, e.org.ID)
	if err != nil || len(list) != 1 || list[0].Handle != "beto" || list[0].Reason != "Sigue con el spam." {
		t.Fatalf("OrgBlocks = %+v %v", list, err)
	}

	if err := e.svc.UnblockInOrg(e.ctx, e.bot, e.org.ID, e.beto.ID); err == nil {
		t.Error("un agente no quita bloqueos")
	}
	if err := e.svc.UnblockInOrg(e.ctx, e.ana, e.org.ID, e.beto.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.UnblockInOrg(e.ctx, e.ana, e.org.ID, e.beto.ID); err == nil {
		t.Error("quitar un bloqueo que ya no está avisa")
	}
	for _, p := range []store.Project{e.proj, other} {
		if err := e.svc.Gate(e.ctx, p, e.beto, community.ActComment); err != nil {
			t.Errorf("desbloqueada vuelve a participar (%s): %v", p.Slug, err)
		}
	}
}

func TestInstanceAppealsListAndAdminRule(t *testing.T) {
	e := newEnv(t)
	cora, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "cora", DisplayName: "cora"})
	if err != nil {
		t.Fatal(err)
	}
	dani, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "dani", DisplayName: "dani"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "docs", Name: "docs", JigdProject: "docs", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{e.ana, cora} {
		if err := e.q.SetInstanceAdmin(e.ctx, store.SetInstanceAdminParams{ID: u.ID, IsInstanceAdmin: true}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := e.q.CountOpenAppealsOfInstance(e.ctx); err != nil || n != 0 {
		t.Fatalf("sin apelaciones = %d %v", n, err)
	}
	sn1, err := e.svc.Sanction(e.ctx, community.SanctionInput{ProjectID: e.proj.ID, By: e.ana, Target: e.beto, Level: community.StepBlock, Note: "Spam."})
	if err != nil {
		t.Fatal(err)
	}
	sn2, err := e.svc.Sanction(e.ctx, community.SanctionInput{ProjectID: other.ID, By: e.ana, Target: dani, Level: community.StepBlock, Note: "Ruido."})
	if err != nil {
		t.Fatal(err)
	}
	ap1, err := e.svc.Appeal(e.ctx, sn1.ID, e.beto, "No fui yo.")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Appeal(e.ctx, sn2.ID, dani, "Fue un error."); err != nil {
		t.Fatal(err)
	}

	// Quien puso la sanción no la resuelve mientras haya otra administradora; la otra sí.
	if _, _, err := e.svc.ResolveAppeal(e.ctx, ap1.ID, e.ana, true, "me arrepiento"); err == nil {
		t.Fatal("quien puso la sanción no decide sobre su apelación")
	}
	if got, _, err := e.svc.ResolveAppeal(e.ctx, ap1.ID, cora, true, "Tiene razón."); err != nil || got.State != "aceptada" {
		t.Fatalf("la otra administradora resuelve: %+v %v", got, err)
	}

	rows, err := e.q.ListAppealsOfInstance(e.ctx, 10)
	if err != nil || len(rows) != 2 {
		t.Fatalf("ListAppealsOfInstance = %d filas, %v", len(rows), err)
	}
	if rows[0].State != "abierta" || rows[0].ProjectSlug != "docs" || rows[0].OrgSlug != "acme" || rows[0].UserHandle != "dani" || rows[0].SanctionByHandle != "ana" {
		t.Errorf("la abierta va primero, con su proyecto: %+v", rows[0])
	}
	if rows[1].State != "aceptada" || rows[1].ResolvedByHandle != "cora" || rows[1].ProjectSlug != "herramientas" {
		t.Errorf("la resuelta va después, con quién la resolvió: %+v", rows[1])
	}
	if n, err := e.q.CountOpenAppealsOfInstance(e.ctx); err != nil || n != 1 {
		t.Errorf("abiertas = %d %v", n, err)
	}

	// Si no hay nadie más que administre, la resuelve quien puso la sanción.
	if err := e.q.SetInstanceAdmin(e.ctx, store.SetInstanceAdminParams{ID: cora.ID, IsInstanceAdmin: false}); err != nil {
		t.Fatal(err)
	}
	if got, _, err := e.svc.ResolveAppeal(e.ctx, rows[0].ID, e.ana, false, "Se queda."); err != nil || got.State != "rechazada" {
		t.Fatalf("una instalación de una sola administradora no se atasca: %+v %v", got, err)
	}
	if n, _ := e.q.CountOpenAppealsOfInstance(e.ctx); n != 0 {
		t.Errorf("ya no quedan abiertas: %d", n)
	}
}

// El veto quita los roles que la cuenta tuviera en los proyectos de la organización, y mientras dure no recibe otro.
func TestElVetoQuitaLosRolesYNoDejaDarOtros(t *testing.T) {
	e := newEnv(t)
	give := func() error {
		return e.q.SetProjectUserRole(e.ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.proj.ID, UserID: &e.beto.ID, Role: "maintainer"})
	}
	roles := func() (n int) {
		if err := e.pool.QueryRow(e.ctx, "SELECT count(*) FROM project_roles WHERE user_id = $1", e.beto.ID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := give(); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.BlockInOrg(e.ctx, e.ana, e.org, e.beto, "Spam."); err != nil {
		t.Fatal(err)
	}
	if n := roles(); n != 0 {
		t.Fatalf("quedaron %d roles", n)
	}
	if err := give(); err == nil {
		t.Fatal("la base dio un rol a quien está vetado")
	}
	if err := e.svc.UnblockInOrg(e.ctx, e.ana, e.org.ID, e.beto.ID); err != nil {
		t.Fatal(err)
	}
	if err := give(); err != nil {
		t.Fatal(err)
	}
}

func TestOrgInteractionLimitAppliesToEveryProject(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	other, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "docs", Name: "docs", JigdProject: "docs", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SetOrgLimit(e.ctx, e.org.ID, e.bot, community.LimitMembersOnly, "24h", 0, ""); err == nil {
		t.Error("un agente no pone límites")
	}
	if _, err := e.svc.SetOrgLimit(e.ctx, e.org.ID, e.ana, community.LimitMembersOnly, "2d", 0, ""); !errors.Is(err, community.ErrBadInput) {
		t.Errorf("plazo que no está en la lista: %v", err)
	}
	if _, err := e.svc.SetOrgLimit(e.ctx, e.org.ID, e.ana, community.LimitMembersOnly, "24h", 0, "oleada"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []store.Project{e.proj, other} {
		err := e.svc.Gate(e.ctx, p, e.beto, community.ActComment)
		if community.GateCode(err) != community.CodeInteractionLimited || !strings.Contains(err.Error(), "organización") {
			t.Fatalf("el límite de la organización alcanza a %s: %v", p.Slug, err)
		}
		if err := e.svc.Gate(e.ctx, p, e.ana, community.ActComment); err != nil {
			t.Errorf("quien tiene rol queda fuera del límite: %v", err)
		}
	}
	limits, err := e.svc.ActiveLimits(e.ctx, other)
	if err != nil || len(limits) != 1 || limits[0].Scope != "org" {
		t.Fatalf("límites vigentes: %v %v", limits, err)
	}
	can, why, err := e.svc.MayParticipate(e.ctx, e.proj, e.beto, false)
	if err != nil || can[community.ActComment] || can[community.ActPropose] || len(why) == 0 {
		t.Fatalf("lo que puede beto: %v %v %v", can, why, err)
	}
	if had, err := e.svc.LiftOrgLimit(e.ctx, e.org.ID, e.ana); err != nil || !had {
		t.Fatalf("quitar: %v %v", had, err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Errorf("sin límite vuelve a participar: %v", err)
	}
	hist, err := e.svc.OrgLimitHistory(e.ctx, e.org.ID, 5)
	if err != nil || len(hist) != 1 || hist[0].LiftedAt == nil || hist[0].By != "ana" {
		t.Errorf("historial: %v %v", hist, err)
	}
}

// El bloqueo por un tiempo frena mientras dura y, al vencer, se quita solo.
func TestOrgBlockTemporal(t *testing.T) {
	e := newEnv(t)
	e.maintainAccess()
	if err := e.svc.BlockInOrgFor(e.ctx, e.ana, e.org, e.beto, "spam", 2); err == nil {
		t.Error("solo valen las duraciones que se ofrecen")
	}
	if err := e.svc.BlockInOrgFor(e.ctx, e.ana, e.org, e.beto, "spam", 7); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err == nil || !strings.Contains(err.Error(), "hasta el ") {
		t.Fatalf("frena y dice hasta cuándo: %v", err)
	}
	if lifted, err := e.svc.LiftExpiredOrgBlocks(e.ctx); err != nil || len(lifted) != 0 {
		t.Fatalf("lo que no venció se queda: %v %v", lifted, err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE org_blocks SET expires_at = now() - interval '1 minute'`); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Gate(e.ctx, e.proj, e.beto, community.ActComment); err != nil {
		t.Fatalf("vencido ya no frena: %v", err)
	}
	lifted, err := e.svc.LiftExpiredOrgBlocks(e.ctx)
	if err != nil || len(lifted) != 1 || lifted[0].UserID != e.beto.ID {
		t.Fatalf("al vencer se quita: %v %v", lifted, err)
	}
}
