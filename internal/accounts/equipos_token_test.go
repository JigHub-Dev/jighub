package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Con un token los equipos piden org.teams marcado, y un agente no los usa para dar ni darse poder.
func TestLosEquiposConUnToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	create := func(c accounts.Caller, slug string) (store.Team, error) {
		return e.svc.CreateTeam(ctx, c, e.org, slug, slug, "")
	}

	_, err := create(e.conToken(e.owner, authz.OrgSettings), "uno")
	wantKind(t, err, accounts.KindForbidden, "la dueña sin marcar")
	team, err := create(e.conToken(e.maint, authz.OrgTeams), "uno")
	if err != nil {
		t.Fatalf("quien mantiene con el permiso marcado: %v", err)
	}
	_, err = create(e.conToken(e.reader, authz.OrgTeams), "dos")
	wantKind(t, err, accounts.KindForbidden, "marcarlo no basta sin el rol")

	bot := e.agenteDe(t, "bot-de-mante", e.maint)
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	agent := e.conToken(bot, authz.OrgTeams)
	if _, err := create(agent, "del-bot"); err != nil {
		t.Fatalf("un agente con el permiso y responsable que puede: %v", err)
	}
	wantKind(t, e.svc.AddTeamMember(ctx, agent, e.org, team.ID, e.reader.Handle), accounts.KindForbidden, "un agente no suma a otra persona")
	wantKind(t, e.svc.AddTeamMember(ctx, agent, e.org, team.ID, e.maint.Handle), accounts.KindForbidden, "ni a quien responde por él")
	wantKind(t, e.svc.AddTeamMember(ctx, agent, e.org, team.ID, bot.Handle), accounts.KindForbidden, "ni a sí mismo")
	if err := e.svc.AddTeamMember(ctx, e.conToken(e.maint, authz.OrgTeams), e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatalf("una persona suma con su token: %v", err)
	}
	wantKind(t, e.svc.DeleteTeam(ctx, agent, e.org, team.ID), accounts.KindForbidden, "borrar")
	wantKind(t, e.svc.SetTeamParent(ctx, agent, e.org, team.ID, nil), accounts.KindForbidden, "colgar de otro")
	wantKind(t, e.svc.SetTeamMaintainer(ctx, agent, e.org, team.ID, e.reader.ID, true), accounts.KindForbidden, "nombrar mantenedor")
	wantKind(t, e.svc.RemoveTeamMember(ctx, agent, e.org, team.ID, e.reader.ID), accounts.KindForbidden, "quitar a quien no pidió")
	if err := e.svc.DeleteTeam(ctx, e.conToken(e.maint, authz.OrgTeams), e.org, team.ID); err != nil {
		t.Fatalf("una persona borra con su token: %v", err)
	}
}

// Un agente pide que se sume a alguien: queda pendiente hasta que lo acepta una persona, y quita o retira solo lo suyo.
func TestUnAgentePideLasAltasDeUnEquipo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "revisores", "Revisores", "")
	if err != nil {
		t.Fatal(err)
	}
	mk := func(handle string) accounts.Caller {
		bot := e.agenteDe(t, handle, e.maint)
		if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		return e.conToken(bot, authz.OrgTeams)
	}
	agent, other := mk("bot-pide"), mk("bot-otro")
	person := e.conToken(e.maint, authz.OrgTeams)
	var told []accounts.TeamAsk
	e.svc.OnTeamAsked = func(_ context.Context, n accounts.TeamAsk) { told = append(told, n) }
	in := func() bool {
		is, err := e.q.IsTeamMember(ctx, store.IsTeamMemberParams{TeamID: team.ID, UserID: e.reader.ID})
		if err != nil {
			t.Fatal(err)
		}
		return is
	}
	pending := func() []store.ListPendingTeamJoinRequestsRow {
		rows, err := e.svc.TeamJoinRequests(ctx, person, e.org, team.ID)
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	ask := func() {
		t.Helper()
		if err := e.svc.RequestTeamMember(ctx, agent, e.org, team.ID, e.reader.Handle); err != nil {
			t.Fatalf("pedir: %v", err)
		}
	}

	ask()
	rows := pending()
	if in() || len(rows) != 1 || rows[0].AskedBy != "bot-pide" || len(told) != 1 || told[0].To.ID != e.reader.ID {
		t.Fatalf("pedido no es sumado: dentro=%v %+v %+v", in(), rows, told)
	}
	wantKind(t, e.svc.RequestTeamMember(ctx, agent, e.org, team.ID, e.reader.Handle), accounts.KindConflict, "dos veces")
	_, err = e.svc.DecideTeamJoin(ctx, agent, e.org, team.ID, rows[0].ID, true)
	wantKind(t, err, accounts.KindForbidden, "el agente acepta lo suyo")
	_, err = e.svc.DecideTeamJoin(ctx, other, e.org, team.ID, rows[0].ID, true)
	wantKind(t, err, accounts.KindForbidden, "otro agente acepta")
	_, err = e.svc.DecideTeamJoin(ctx, other, e.org, team.ID, rows[0].ID, false)
	wantKind(t, err, accounts.KindForbidden, "otro agente retira lo ajeno")
	wantKind(t, e.svc.RemoveTeamMember(ctx, other, e.org, team.ID, e.reader.ID), accounts.KindForbidden, "otro agente retira lo ajeno al quitar")

	// El que la pidió la retira.
	if err := e.svc.RemoveTeamMember(ctx, agent, e.org, team.ID, e.reader.ID); err != nil {
		t.Fatalf("retirar la suya: %v", err)
	}
	if len(pending()) != 0 || in() {
		t.Fatal("la petición retirada sigue ahí")
	}

	// La acepta una persona; entonces el que la pidió puede deshacerla, y otro no.
	ask()
	if _, err := e.svc.DecideTeamJoin(ctx, person, e.org, team.ID, pending()[0].ID, true); err != nil {
		t.Fatalf("una persona acepta: %v", err)
	}
	if !in() {
		t.Fatal("aceptada y no está")
	}
	wantKind(t, e.svc.RemoveTeamMember(ctx, other, e.org, team.ID, e.reader.ID), accounts.KindForbidden, "otro agente quita")
	if err := e.svc.RemoveTeamMember(ctx, agent, e.org, team.ID, e.reader.ID); err != nil || in() {
		t.Fatalf("quitar a quien él pidió: %v", err)
	}
	// Si vuelve a entrar porque la suma una persona, ya no es suyo.
	if err := e.svc.AddTeamMember(ctx, person, e.org, team.ID, e.reader.Handle); err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RemoveTeamMember(ctx, agent, e.org, team.ID, e.reader.ID), accounts.KindForbidden, "lo que sumó una persona")

	// Pedir pide el permiso, y no alcanza la organización de otro.
	wantKind(t, e.svc.RequestTeamMember(ctx, e.conToken(e.maint, authz.OrgRead), e.org, team.ID, e.owner.Handle), accounts.KindForbidden, "sin marcar")
	far := e.otraOrg(t)
	theirs, err := e.svc.CreateTeam(ctx, e.caller(e.admin), far, "ajeno", "Ajeno", "")
	if err != nil {
		t.Fatal(err)
	}
	wantKind(t, e.svc.RequestTeamMember(ctx, agent, far, theirs.ID, e.owner.Handle), accounts.KindForbidden, "pedir en la ajena")
	wantKind(t, e.svc.RequestTeamMember(ctx, agent, e.org, theirs.ID, e.owner.Handle), accounts.KindNotFound, "su equipo desde la mía")
}

// Un enlace de invitación da acceso a quien lo abre: un agente no lo crea, ni con el permiso marcado.
func TestUnAgenteNoCreaEnlacesDeInvitacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	bot := e.agenteDe(t, "bot-invita", e.owner)
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	_, _, err := e.svc.CreateLink(ctx, e.conToken(bot, authz.OrgInvites), e.org, nil, accounts.LinkSpec{Role: authz.RoleReader})
	wantKind(t, err, accounts.KindForbidden, "el agente crea un enlace")
	if _, _, err := e.svc.CreateLink(ctx, e.conToken(e.owner, authz.OrgInvites), e.org, nil, accounts.LinkSpec{Role: authz.RoleReader}); err != nil {
		t.Fatalf("su dueña, con su token: %v", err)
	}
}

// El permiso de una organización no alcanza los equipos de otra, ni con su identificador.
func TestLosEquiposDeOtraOrganizacionNoSeTocan(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	other := e.otraOrg(t)
	theirs, err := e.svc.CreateTeam(ctx, e.caller(e.admin), other, "ajeno", "Ajeno", "")
	if err != nil {
		t.Fatal(err)
	}
	mine := e.conToken(e.owner, authz.OrgTeams)
	_, err = e.svc.CreateTeam(ctx, mine, other, "colado", "Colado", "")
	wantKind(t, err, accounts.KindForbidden, "crear en la ajena")
	wantKind(t, e.svc.AddTeamMember(ctx, mine, other, theirs.ID, e.owner.Handle), accounts.KindForbidden, "sumarse en la ajena")
	wantKind(t, e.svc.DeleteTeam(ctx, mine, other, theirs.ID), accounts.KindForbidden, "borrar en la ajena")
	wantKind(t, e.svc.AddTeamMember(ctx, mine, e.org, theirs.ID, e.reader.Handle), accounts.KindNotFound, "su equipo desde la mía")
	wantKind(t, e.svc.DeleteTeam(ctx, mine, e.org, theirs.ID), accounts.KindNotFound, "borrar su equipo desde la mía")
}
