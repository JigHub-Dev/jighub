package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestAgentHoursPageOnlyForWhoAnswersForTheAgent(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	user := func(handle string) store.User {
		u, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	bot, eva := user("bot"), user("eva")
	e.sql(t, "UPDATE users SET kind = 'agent', responsible_user_id = $1 WHERE id = $2", ana.ID, bot.ID)
	const path = "/ajustes/agentes/bot/horario"
	rows := func() int {
		var n int
		if err := e.pool(t).QueryRow(ctx, "SELECT count(*) FROM agent_hours").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	week := url.Values{"zona": {"America/Bogota"}, "dia": {"1", "2"}, "desde": {"09:00"}, "hasta": {"17:00"}}

	for _, who := range []store.User{bot, eva} {
		e.sessionFor(t, who.ID)
		e.postForm(t, path, week)
		if rows() != 0 {
			t.Fatalf("%s pudo poner el horario", who.Handle)
		}
	}
	e.sessionFor(t, ana.ID)
	if w := e.postForm(t, path, url.Values{"zona": {"Marte/Olimpo"}, "dia": {"1"}, "desde": {"09:00"}, "hasta": {"17:00"}}); w.Code != 422 || rows() != 0 {
		t.Fatalf("zona mala: %d", w.Code)
	}
	e.postForm(t, path, week)
	if page := body(e.get(t, path)); rows() != 1 || !strings.Contains(page, "America/Bogota") || !strings.Contains(page, "No se frena") {
		t.Fatalf("guardar: %d filas", rows())
	}
	if page := body(e.get(t, "/ajustes/agentes/bot")); !strings.Contains(page, path) {
		t.Error("la página del agente no enlaza el horario")
	}
	e.postForm(t, path, url.Values{"quitar": {"si"}})
	if rows() != 0 {
		t.Fatal("no se quitó")
	}
}
