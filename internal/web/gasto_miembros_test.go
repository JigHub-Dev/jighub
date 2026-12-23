package web_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/store"
)

// En un proyecto público, quién gastó, con qué modelo y su tope son de los miembros: sin cuenta y con cuenta sin serlo solo sale
// el total del periodo, y nada en la página del cambio.
func TestGastoSoloDeLosMiembros(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	mk := func(h string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	zulema, nora, lola := mk("zulema"), mk("nora"), mk("lola") // nora: solo cuenta; lola: lectora del proyecto
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &lola.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	e.sql(t, `INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, change_tx)
		VALUES ($1, $2, 'a', $3, 'modelo-reservado', 4321, 0, 0, 0, 2)`, p.ID, zulema.ID, time.Now().UTC())
	e.sql(t, `INSERT INTO token_budgets (project_id, account_id, period, tokens, since) VALUES ($1, $2, 'day', 987654, now())`, p.ID, zulema.ID)

	const gasto, cambio = "/equipo/jig/gasto", "/equipo/jig/cambio/2"
	sinSerMiembro := func(quien string) {
		t.Helper()
		t.Log(quien)
		unseen(t, expect(t, e.get(t, gasto), 200, "4.321"), "zulema", "modelo-reservado", "987.654", "Cuánto rinde")
		unseen(t, expect(t, e.get(t, gasto+"?format=csv"), 403), "zulema", "modelo-reservado", "4321")
		unseen(t, expect(t, e.get(t, cambio), 200), "zulema", "modelo-reservado", "4.321")
	}
	e.cookie = nil
	sinSerMiembro("sin cuenta")
	e.sessionFor(t, nora.ID)
	sinSerMiembro("con cuenta, sin ser miembro")
	e.sessionFor(t, lola.ID)
	expect(t, e.get(t, gasto), 200, "4.321", "zulema", "modelo-reservado", "987.654", "Cuánto rinde", "del gasto no tiene @N")
	expect(t, e.get(t, gasto+"?format=csv&dias=7"), 200, "tokens_sin_cambio", "modelo,modelo-reservado,", "persona,zulema,")
	expect(t, e.get(t, cambio), 200, "zulema", "modelo-reservado", "4.321")
}
