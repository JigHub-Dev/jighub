package approvals_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Borrar o confirmar la credencial no devuelve el voto a quien lanzó al agente, y vale también para un agente personal ajeno.
func TestQuienLanzoQuedaAnotado(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	user := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	beto, fede, gil, dora := user("beto"), user("fede"), user("gil"), user("dora")
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "bot", ResponsibleUserID: &beto.ID})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// fede (no responde por bot) le crea un token y una política; gil confirma la política. Luego se borra todo.
	exec(`INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, created_by, expires_at)
		VALUES ($1, 't', 'p', '\x01', '{project.land}', $2, now() + interval '1 day')`, bot.ID, fede.ID)
	exec(`INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		VALUES ($1, 'ci', 'https://ci.example', 'jighub', '{"sub":"x"}', $2, '{project.land}', $3)`, org.ID, bot.ID, dora.ID)
	exec(`UPDATE trust_policies SET created_by = $1, expires_at = now() + interval '90 days'`, gil.ID)
	exec(`DELETE FROM trust_policies`)
	exec(`DELETE FROM api_tokens`)

	ids, err := approvals.Launchers(ctx, q, org.ID, "bot", approvals.Span{})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{fede, dora, gil} {
		if !slices.Contains(ids, u.ID) {
			t.Errorf("%s lanzó al agente y ya no consta", u.Handle)
		}
	}
	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	held := jigd.Approval{ID: "A1", State: "pending", Agent: "bot"}
	for _, c := range []struct {
		u    store.User
		want bool
	}{{fede, true}, {dora, true}, {gil, true}, {beto, true}, {user("eva"), false}} {
		st, err := rule.Standing(ctx, p, authz.ActorOf(c.u), held)
		if err != nil || st.Own != c.want {
			t.Errorf("%s: propio %v (%v), se esperaba %v", c.u.Handle, st.Own, err, c.want)
		}
	}
}

// Quien creó la política fijó las condiciones hacia su CI: que otra persona la confirme no le devuelve el voto sobre lo que entre.
func TestConfirmarNoBorraAQuienFijoLasCondiciones(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	user := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	dora, gil := user("dora"), user("gil")
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "bot", ResponsibleOrgID: &org.ID})
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Lo que entra dentro de una hora, ya lejos del margen.
	later := time.Now().Add(time.Hour).UnixMilli()
	check := func(step string, wantDora, wantGil bool) {
		t.Helper()
		ids, err := approvals.Launchers(ctx, q, org.ID, "bot", approvals.SpanOf(later, later))
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(ids, dora.ID) != wantDora || slices.Contains(ids, gil.ID) != wantGil {
			t.Errorf("%s: dora %v, gil %v", step, slices.Contains(ids, dora.ID), slices.Contains(ids, gil.ID))
		}
	}
	exec(`INSERT INTO trust_policies (org_id, name, issuer, audience, conditions, agent_id, permissions, created_by)
		VALUES ($1, 'ci', 'https://ci.example', 'jighub', '{"sub":"de-dora"}', $2, '{project.land}', $3)`, org.ID, bot.ID, dora.ID)
	exec(`UPDATE trust_policies SET created_by = $1, expires_at = now() + interval '90 days'`, gil.ID)
	check("confirmada por gil", true, true)
	exec(`UPDATE trust_policies SET expires_at = now()`)
	check("caducada", false, false)
	exec(`UPDATE trust_policies SET created_by = $1, expires_at = now() + interval '90 days'`, gil.ID)
	check("renovada por gil", true, true)
	exec(`DELETE FROM trust_policies`)
	check("borrada", false, false)
}

func TestElSufijoDelInjertoNoEscondeQuienEdito(t *testing.T) {
	motive := "Aplica la sugerencia de @ana en a.txt:1 (comentada en @1, aplicada por @carmen), editada por @gil (injerto de propuesta/3@2)"
	if got := approvals.Editors(motive); !slices.Equal(got, []string{"gil"}) {
		t.Fatalf("editores: %v", got)
	}
}
