package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["POST /api/v1/agents/{handle}/pause"] = struct{ api, web string }{"account.sessions", "quien gestiona al agente, desde su página; el propio agente, sin permiso"}
	escrituras["POST /api/v1/agents/{handle}/revoke-credentials"] = struct{ api, web string }{"account.sessions", "quien gestiona al agente, desde su página; el propio agente, sin permiso"}
}

// Frenar a un agente: lo hace él mismo o quien responde por él; otra cuenta no lo toca ni sabe que existe. La pausa conserva
// las credenciales: al quitarla vuelven a valer.
func TestPausarUnAgente(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})

	orgBot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-acme", DisplayName: "Bot de Acme", ResponsibleOrgID: &m.org.ID, CreatedBy: &m.olga.ID})
	if err != nil {
		t.Fatal(err)
	}
	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.UserRead, authz.AccountSessions)
	plain := m.token(t, m.ana, m.ana, authz.ProjectRead)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.AccountSessions)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)
	other := m.token(t, orgBot, m.olga, authz.ProjectRead, authz.UserRead)

	works := func(token string) bool {
		code, _, _ := m.send("GET", "/api/v1/user", token, "")
		return code == http.StatusOK
	}
	pause := func(handle, token string) int {
		code, _, _ := m.send("POST", "/api/v1/agents/"+handle+"/pause", token, `{"reason":"en bucle"}`)
		return code
	}

	if code := pause(m.bot.Handle, plain); code != http.StatusForbidden || !works(bot) {
		t.Fatalf("sin account.sessions: %d", code)
	}
	for name, token := range map[string]string{"otra persona": beto, "otro agente": other} {
		if code := pause(m.bot.Handle, token); code != http.StatusNotFound || !works(bot) {
			t.Fatalf("%s: %d", name, code)
		}
		if code := pause("no-existe", token); code != http.StatusNotFound {
			t.Fatalf("%s, inexistente: %d", name, code)
		}
	}
	// A un agente se le dice qué sí puede hacer, con el mismo texto exista el otro o no.
	for _, handle := range []string{m.bot.Handle, "no-existe"} {
		_, obj, _ := m.send("POST", "/api/v1/agents/"+handle+"/pause", other, `{}`)
		if got, _ := json.Marshal(obj); !strings.Contains(string(got), "ask_question") {
			t.Fatalf("agente frenando a %s: %s", handle, got)
		}
	}
	if code := pause(orgBot.Handle, ana); code != http.StatusNotFound || !works(other) {
		t.Fatalf("agente de una organización ajena: %d", code)
	}

	if code := pause(m.bot.Handle, bot); code != http.StatusOK {
		t.Fatalf("pausarse a sí mismo: %d", code)
	}
	if code, obj, _ := m.send("GET", "/api/v1/user", bot, ""); code != http.StatusUnauthorized {
		t.Fatalf("en pausa sigue entrando: %d %v", code, obj)
	}
	cur, err := m.q.GetUser(ctx, m.bot.ID)
	if err != nil || !cur.PausedAt.Valid || cur.PauseReason != "en bucle" {
		t.Fatalf("pausa sin guardar: %+v %v", cur, err)
	}
	if code := pause(m.bot.Handle, ana); code != http.StatusConflict {
		t.Fatalf("pausar dos veces: %d", code)
	}

	// Quitarla no se puede por la API ni con la sesión de otra cuenta.
	if err := m.acc.UnpauseAgent(ctx, m.caller(m.beto), cur); err == nil {
		t.Fatal("otra persona quitó la pausa")
	}
	if err := m.acc.UnpauseAgent(ctx, m.caller(m.ana), cur); err != nil {
		t.Fatal(err)
	}
	if !works(bot) {
		t.Fatal("al quitar la pausa el token de siempre no vale")
	}
	if code := pause(m.bot.Handle, ana); code != http.StatusOK || works(bot) {
		t.Fatalf("su responsable: %d", code)
	}
}

// Cortar las credenciales: otra cuenta no puede; el agente corta las suyas y ninguna vuelve a valer.
func TestCortarLasCredencialesDeUnAgente(t *testing.T) {
	m := withAccounts(t)
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc})

	ana := m.token(t, m.ana, m.ana, authz.ProjectRead, authz.UserRead, authz.AccountSessions)
	beto := m.token(t, m.beto, m.beto, authz.ProjectRead, authz.AccountSessions)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)
	spare := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.UserRead)

	works := func(token string) bool {
		code, _, _ := m.send("GET", "/api/v1/user", token, "")
		return code == http.StatusOK
	}
	cut := func(token string) (int, map[string]any) {
		code, obj, _ := m.send("POST", "/api/v1/agents/"+m.bot.Handle+"/revoke-credentials", token, "")
		return code, obj
	}

	if code, _ := cut(beto); code != http.StatusNotFound || !works(bot) || !works(spare) {
		t.Fatalf("otra persona: %d", code)
	}
	code, obj := cut(bot)
	if code != http.StatusOK || obj["tokens"] != float64(2) {
		t.Fatalf("cortarse a sí mismo: %d %v", code, obj)
	}
	if works(bot) || works(spare) {
		t.Fatal("queda un token del agente vigente")
	}
	if !works(ana) {
		t.Fatal("se cortó también a la responsable")
	}
	if code, obj := cut(ana); code != http.StatusOK || obj["tokens"] != float64(0) {
		t.Fatalf("sin nada que cortar: %d %v", code, obj)
	}
}
