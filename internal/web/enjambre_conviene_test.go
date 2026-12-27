package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// «Qué agente conviene» es de los miembros; con pocos cambios lo dice y no enseña porcentaje, y el gasto es el declarado.
func TestEnjambreQueAgenteConviene(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robotito", DisplayName: "Robotito", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO trunk_index (project_id, tx, parent, kind, of_tx, agent, motive, task, folder, files, has_notes, landed_at) VALUES ($1, 900001, 900000, 'land', NULL, 'bot', 'm', 't', 'c', 1, false, now() - interval '40 days')`, []any{p.ID}},
		{`INSERT INTO change_authorship (project_id, tx, author_id, source) VALUES ($1, 900001, $2, 'token')`, []any{p.ID, bot.ID}},
		{`INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, change_tx) VALUES ($1, $2, 'k', current_date - 40, 'm', 1234, 0, 0, 0, 900001)`, []any{p.ID, bot.ID}},
	} {
		if _, err := e.pl.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	const url = "/equipo/jig/enjambre"
	page := body(e.get(t, url))
	_, section, found := strings.Cut(page, `id="conviene"`)
	section, _, _ = strings.Cut(section, "</details>")
	if !found || !strings.Contains(section, "robotito") || !strings.Contains(section, "Pocos datos") {
		t.Fatalf("miembro: %q", section)
	}
	if strings.Contains(section, "%") || strings.Contains(section, "No se pudo leer") || strings.Contains(section, "no se pudo leer") {
		t.Errorf("con un solo cambio no hay porcentaje: %q", section)
	}
	nora, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nora.ID)
	if w := e.get(t, url); w.Code == http.StatusOK && strings.Contains(body(w), `id="conviene"`) {
		t.Error("quien no es miembro lo ve")
	}
}
