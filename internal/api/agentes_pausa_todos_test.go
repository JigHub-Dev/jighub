package api_test

import (
	"context"
	"net/http"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["POST /api/v1/user/agents/pause"] = struct{ api, web string }{"account.sessions", "quien gestiona los agentes, desde su lista"}
}

// Pausar todos: cada cuenta frena solo lo suyo; de una organización ajena no se sabe nada y un agente no frena a otros.
func TestPausarTodosLosAgentes(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})

	orgBot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-acme", DisplayName: "Bot de Acme", ResponsibleOrgID: &m.org.ID, CreatedBy: &m.olga.ID})
	if err != nil {
		t.Fatal(err)
	}
	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.AccountSessions)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.AccountSessions)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead)

	all := func(token, body string) (int, map[string]any) {
		code, obj, _ := m.send("POST", "/api/v1/user/agents/pause", token, body)
		return code, obj
	}
	paused := func(a store.User) bool {
		cur, err := m.q.GetUser(ctx, a.ID)
		if err != nil {
			t.Fatal(err)
		}
		return cur.PausedAt.Valid
	}

	if code, _ := all(bot, `{}`); code != http.StatusForbidden || paused(m.bot) {
		t.Fatalf("un agente frenando a otros: %d", code)
	}
	if code, _ := all(beto, `{}`); code != http.StatusOK || paused(m.bot) || paused(orgBot) {
		t.Fatalf("otra persona: %d", code)
	}
	for _, org := range []string{m.org.Slug, "no-existe"} {
		if code, _ := all(beto, `{"org":"`+org+`"}`); code != http.StatusNotFound || paused(orgBot) {
			t.Fatalf("organización ajena %q: %d", org, code)
		}
	}
	code, obj := all(ana, `{"reason":"algo va mal"}`)
	if code != http.StatusOK || !paused(m.bot) || paused(orgBot) {
		t.Fatalf("los suyos: %d %v", code, obj)
	}
	if list, _ := obj["paused"].([]any); len(list) != 1 {
		t.Fatalf("pausados: %v", obj)
	}
	if code, obj := all(ana, `{}`); code != http.StatusOK || len(obj["paused"].([]any)) != 0 {
		t.Fatalf("repetir: %d %v", code, obj)
	}
}
