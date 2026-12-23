package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// El reparto de revisiones lo cambia quien puede cambiar quién está en el equipo; apagado de fábrica.
func TestElRepartoDeUnEquipoLoCambiaQuienLoGestiona(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team, err := e.svc.CreateTeam(ctx, e.caller(e.owner), e.org, "nucleo", "Núcleo", "")
	if err != nil {
		t.Fatal(err)
	}
	rule := func() store.TeamReviewRule {
		r, err := e.svc.TeamReviewRule(ctx, team.ID)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if rule().On() {
		t.Fatal("de fábrica va apagado")
	}
	set := func(c accounts.Caller, method string, count int) error {
		return e.svc.SetTeamReviewRule(ctx, c, e.org, team.ID, method, count)
	}
	wantKind(t, set(e.caller(e.reader), "carga", 2), accounts.KindForbidden, "quien no gestiona el equipo")
	wantKind(t, set(e.caller(e.owner), "azar", 2), accounts.KindInvalid, "método que no hay")
	wantKind(t, set(e.caller(e.owner), "carga", 11), accounts.KindInvalid, "demasiadas")
	if err := set(e.caller(e.maint), "turno", 0); err != nil {
		t.Fatal(err)
	}
	if got := rule(); got != (store.TeamReviewRule{Method: "turno", Count: 1}) {
		t.Errorf("sin cuántas, una: %+v", got)
	}
	bot := e.agenteDe(t, "bot-reparte", e.maint)
	if err := e.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	wantKind(t, set(e.conToken(bot), "carga", 2), accounts.KindForbidden, "un agente sin org.teams marcado")
	if err := set(e.conToken(bot, authz.OrgTeams), "carga", 2); err != nil {
		t.Fatalf("un agente con el permiso y responsable que puede: %v", err)
	}
	if err := set(e.caller(e.owner), "", 7); err != nil {
		t.Fatal(err)
	}
	if rule().On() {
		t.Error("apagado")
	}
}
