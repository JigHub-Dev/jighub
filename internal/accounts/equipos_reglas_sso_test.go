package accounts_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// Un equipo que llena una regla de grupo del SSO solo lo cuelga de otro quien es dueño: quien entre heredaría lo del padre.
func TestColgarUnEquipoDeReglaDeSSOEsDeDuenos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	team := func(slug string) uuid.UUID {
		t.Helper()
		x, err := e.svc.CreateTeam(ctx, e.caller(e.maint), e.org, slug, slug, "")
		if err != nil {
			t.Fatal(err)
		}
		return x.ID
	}
	top, ruled, under, free := team("arriba"), team("con-regla"), team("debajo"), team("libre")
	if err := e.svc.SetTeamParent(ctx, e.caller(e.owner), e.org, ruled, &under); err != nil {
		t.Fatal(err)
	}
	conn, err := e.q.CreateSSOConnection(ctx, store.CreateSSOConnectionParams{ID: uuid.New(), OrgID: e.org.ID, Name: "IdP",
		Issuer: "https://idp.acme.test", ClientID: "jighub", ClientSecretSealed: []byte("sellado"), AllowedDomains: []string{"acme.test"},
		DefaultRole: "reader", AcceptedAmr: []string{}, SessionHours: 168})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.CreateSSOGroupRule(ctx, store.CreateSSOGroupRuleParams{OrgID: e.org.ID, ConnectionID: conn.ID, GroupValue: "ingenieria",
		TeamID: &ruled}); err != nil {
		t.Fatal(err)
	}
	// Ni el equipo de la regla ni el que lo tiene debajo.
	for _, id := range []uuid.UUID{ruled, under} {
		wantKind(t, e.svc.SetTeamParent(ctx, e.caller(e.maint), e.org, id, &top), accounts.KindForbidden, "quien mantiene")
	}
	if err := e.svc.SetTeamParent(ctx, e.caller(e.maint), e.org, free, &top); err != nil {
		t.Errorf("un equipo sin regla: %v", err)
	}
	if err := e.svc.SetTeamParent(ctx, e.caller(e.owner), e.org, under, &top); err != nil {
		t.Errorf("la dueña: %v", err)
	}
}
