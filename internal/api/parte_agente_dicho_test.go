package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/bitacora"
	"jighub/internal/store"
)

// El informe de un agente trae lo que abrió y comentó en el periodo, para él y quien responde por él; a otro miembro del
// proyecto no se le añade.
func TestElInformeDeUnAgenteDiceLoQueAbrioYComento(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	m.h = api.New(api.Deps{Q: m.q, Authz: authz.New(m.q), Tokens: m.tok, BaseURL: "https://hub.example.com", Accounts: m.acc,
		Activity: bitacora.New(m.pool, authz.New(m.q))})
	if err := m.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: m.org.ID, ProjectID: m.priv.ID, UserID: &m.bot.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name) VALUES ($1, 1, 'qx-abierto-hoy', 'agent', $2, $3)`,
		`INSERT INTO conv_comments (project_id, subject_kind, subject_key, author_kind, author_id, author_name, body)
			VALUES ($1, 'issue', '1', 'agent', $2, $3, 'hecho')`,
	} {
		if _, err := m.pool.Exec(ctx, sql, m.priv.ID, m.bot.ID, m.bot.Handle); err != nil {
			t.Fatal(err)
		}
	}
	path := "/api/v1/agents/" + m.bot.Handle + "/report?hours=8"
	read := func(token string) (int, string) {
		t.Helper()
		code, obj, _ := m.send("GET", path, token, "")
		b, err := json.Marshal(obj["said"])
		if err != nil {
			t.Fatal(err)
		}
		return code, string(b)
	}
	for quien, token := range map[string]string{
		"su persona": m.token(t, m.ana, m.ana, authz.ProjectRead, authz.AccountSessions),
		"él mismo":   m.token(t, m.bot, m.ana, authz.ProjectRead),
	} {
		code, said := read(token)
		if code != http.StatusOK || !strings.Contains(said, "qx-abierto-hoy") || !strings.Contains(said, "en un issue") ||
			!strings.Contains(said, "https://hub.example.com/acme/cerrado/issues/1") {
			t.Errorf("%s: %d %s", quien, code, said)
		}
	}
	// Sin account.sessions no responde por él: como miembro ve el informe del proyecto, sin esto.
	if code, said := read(m.token(t, m.ana, m.ana, authz.ProjectRead)); code != http.StatusOK || said != "[]" {
		t.Errorf("sin account.sessions: %d %s", code, said)
	}
}
