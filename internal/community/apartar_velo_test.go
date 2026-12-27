package community_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// El velo de lo apartado: con bloqueo en cualquier sentido (también por el responsable del agente) no se dice quién es, y el
// responsable oculto no se nombra; las cuentas y los bloqueos de toda la lista se leen en dos consultas.
func TestVeilClaimsReadsAccountsAtOnce(t *testing.T) {
	e := newEnv(t)
	mk := func(h string) store.User {
		u, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	viewer, mutes, muted, free, shy := mk("mira"), mk("bloquea"), mk("bloqueada"), mk("libre"), mk("reservada")
	agent := func(h string, of store.User) store.User {
		u, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleUserID: &of.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	botMutes, botShy := agent("bot-bloquea", mutes), agent("bot-reservada", shy)
	if err := e.svc.BlockUser(e.ctx, mutes, viewer); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.BlockUser(e.ctx, viewer, muted); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(e.ctx, `UPDATE users SET profile_hidden = true WHERE id = $1`, shy.ID); err != nil {
		t.Fatal(err)
	}

	pool, asked := dbtest.Contado(t, e.pool)
	svc := community.New(pool, store.New(pool))
	claims := func() []community.TaskClaim {
		claim := func(holder store.User, resp *store.User) community.TaskClaim {
			c := community.TaskClaim{UserID: holder.ID, Handle: holder.Handle}
			if resp != nil {
				c.Responsible, c.ResponsibleUser = resp.Handle, &resp.ID
			}
			return c
		}
		return []community.TaskClaim{claim(mutes, nil), claim(muted, nil), claim(botMutes, &mutes), claim(free, nil),
			claim(botShy, &shy), claim(e.bot, &e.ana)}
	}
	check := func(who *store.User, want [][2]string, queries int) {
		t.Helper()
		actor := authz.Anonymous()
		if who != nil {
			actor = authz.ActorOf(*who)
		}
		list := claims()
		asked.Tomar("")
		if err := svc.VeilClaims(e.ctx, actor, who, list); err != nil {
			t.Fatal(err)
		}
		idas := asked.Idas()
		if n := len(asked.Tomar("")); n != queries || idas != queries {
			t.Errorf("%d consultas en %d idas, se esperaban %d", n, idas, queries)
		}
		for i, c := range list {
			if got := [2]string{c.Handle, c.Responsible}; got != want[i] {
				t.Errorf("fila %d: %q, se esperaba %q", i, got, want[i])
			}
		}
	}
	check(&viewer, [][2]string{{"", ""}, {"", ""}, {"", ""}, {"libre", ""}, {"bot-reservada", ""}, {e.bot.Handle, "ana"}}, 2)
	check(nil, [][2]string{{"bloquea", ""}, {"bloqueada", ""}, {"bot-bloquea", "bloquea"}, {"libre", ""}, {"bot-reservada", ""},
		{e.bot.Handle, "ana"}}, 1)
	// Sin cuenta conocida la lista no se enseña a medias.
	if err := svc.VeilClaims(e.ctx, authz.ActorOf(viewer), &viewer, []community.TaskClaim{{UserID: uuid.New(), Handle: "nadie"}}); err == nil {
		t.Error("una cuenta que no está se dio por buena")
	}
}
