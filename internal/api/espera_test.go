package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/proposals"
)

// «Todo lo que espera de mí»: un enjambre parado y un agente parado salen a quien puede reanudarlos; a quien no tiene acceso
// y a un agente no les sale nada de eso.
func TestLoQueEsperaSoloAQuienPuedeResolverlo(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	a := api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})
	a.SetProposals(api.ProposalTools{Props: proposals.New(m.pool, m.q, &apiJig{}, conv.New(m.pool, m.q), nil)}) // /user/review-queue
	m.h = a
	if err := m.acc.HaltProject(ctx, m.caller(m.olga), m.priv, "acme/cerrado", "en bucle"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.acc.HaltAgents(ctx, m.caller(m.ana), ""); err != nil {
		t.Fatal(err)
	}

	olga := m.token(t, m.olga, m.olga, authz.UserRead, authz.ProjectRead, authz.ProjectSettings)
	ana := m.token(t, m.ana, m.ana, authz.UserRead, authz.ProjectRead, authz.AccountSessions)
	short := m.token(t, m.ana, m.ana, authz.UserRead, authz.ProjectRead)
	beto := m.token(t, m.beto, m.beto, authz.UserRead, authz.ProjectRead)
	bot := m.token(t, m.bot, m.ana, authz.UserRead, authz.ProjectRead)

	brakes := func(token string) []string {
		t.Helper()
		code, obj, _ := m.send("GET", "/api/v1/user/review-queue?scope=all&only=freno", token, "")
		if code != http.StatusOK {
			t.Fatalf("lista: %d %v", code, obj)
		}
		var out []string
		items, _ := obj["items"].([]any)
		for _, x := range items {
			out = append(out, x.(map[string]any)["url"].(string))
		}
		return out
	}
	if got := brakes(olga); len(got) != 1 || got[0] != "https://hub.example.com/acme/cerrado/enjambre" {
		t.Errorf("la dueña: %v", got)
	}
	if got := brakes(ana); len(got) != 1 || got[0] != "https://hub.example.com/ajustes/agentes/claude-ana" {
		t.Errorf("la responsable del agente: %v", got)
	}
	for name, token := range map[string]string{"sin account.sessions": short, "sin acceso": beto, "un agente": bot} {
		if got := brakes(token); len(got) != 0 {
			t.Errorf("%s ve %v", name, got)
		}
	}
	if code, obj, _ := m.send("GET", "/api/v1/user/review-queue?only=freno", olga, ""); code != http.StatusUnprocessableEntity {
		t.Errorf("sin scope=all no hay frenos: %d %v", code, obj)
	}
	if code, _, _ := m.send("GET", "/api/v1/user/review-queue?scope=all", "", ""); code != http.StatusUnauthorized {
		t.Errorf("sin token: %d", code)
	}
}
