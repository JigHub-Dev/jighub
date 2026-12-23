package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/aparatos"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Cada quien ve de un vistazo sus agentes; otra cuenta no ve ni su nombre ni lo que hacen.
func TestAgentesDeUnVistazoSoloLosPropios(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc,
		Sessions: aparatos.New(m.pool, authz.New(m.q))})
	orgBot, err := m.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot-acme", DisplayName: "Bot de Acme", ResponsibleOrgID: &m.org.ID, CreatedBy: &m.olga.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: m.org.ID, ProjectID: m.priv.ID, UserID: &m.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	perms := []authz.Action{authz.ProjectRead, authz.AccountSessions}
	ana := m.token(t, m.ana, m.ana, perms...)
	beto := m.token(t, m.beto, m.beto, perms...)
	olga := m.token(t, m.olga, m.olga, perms...)
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead)

	list := func(path, token string) string {
		code, obj, _ := m.send("GET", path, token, "")
		if code != http.StatusOK {
			t.Fatalf("%s: %d %v", path, code, obj)
		}
		b, err := json.Marshal(obj)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	const route = "/api/v1/user/agents"
	// Un traspaso sin contestar lo ven quien responde y el propio agente; la otra cuenta sigue sin ver nada.
	if _, err := m.q.CreateAgentTransfer(ctx, store.CreateAgentTransferParams{AgentID: m.bot.ID, FromUser: m.ana.ID, ToUser: m.beto.ID,
		ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	for who, token := range map[string]string{"Ana": ana, "el agente": bot} {
		if got := list(route, token); !strings.Contains(got, `"pending_transfer"`) || !strings.Contains(got, `"to":"`+m.beto.Handle+`"`) {
			t.Fatalf("%s no ve el traspaso: %s", who, got)
		}
	}
	if got := list(route, olga); strings.Contains(got, "pending_transfer") {
		t.Fatalf("Olga ve un traspaso ajeno: %s", got)
	}
	if got := list(route, ana); !strings.Contains(got, m.bot.Handle) || !strings.Contains(got, "acme/cerrado") || strings.Contains(got, orgBot.Handle) {
		t.Fatalf("Ana: %s", got)
	}
	if got := list(route, beto); strings.Contains(got, m.bot.Handle) || strings.Contains(got, orgBot.Handle) || strings.Contains(got, "cerrado") {
		t.Fatalf("Beto ve lo ajeno: %s", got)
	}
	// La dueña ve el de su organización, no el personal de otra persona.
	if got := list(route+"?org=acme", olga); !strings.Contains(got, orgBot.Handle) || strings.Contains(got, m.bot.Handle) {
		t.Fatalf("Olga: %s", got)
	}
	if got := list(route, bot); !strings.Contains(got, m.bot.Handle) || strings.Contains(got, orgBot.Handle) {
		t.Fatalf("el agente: %s", got)
	}
	plain := m.token(t, m.ana, m.ana, authz.ProjectRead)
	if code, obj, _ := m.send("GET", route, plain, ""); code != http.StatusForbidden {
		t.Fatalf("sin permiso: %d %v", code, obj)
	}
}
