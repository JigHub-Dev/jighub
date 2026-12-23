package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestAgentQueueRulesPageOnlyForWhoAnswersForTheAgent(t *testing.T) {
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
	const path = "/ajustes/agentes/bot/cola"
	rows := func() int {
		var n int
		if err := e.pool(t).QueryRow(ctx, "SELECT count(*) FROM agent_queue_rules").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	form := url.Values{"etiquetas": {"docs"}, "carpetas": {"internal/web"}}

	for _, who := range []store.User{bot, eva} {
		e.sessionFor(t, who.ID)
		e.postForm(t, path, form)
		if rows() != 0 {
			t.Fatalf("%s pudo poner las reglas", who.Handle)
		}
	}
	e.sessionFor(t, ana.ID)
	if w := e.postForm(t, path, url.Values{"carpetas": {"../fuera"}}); w.Code != 422 || rows() != 0 {
		t.Fatalf("carpeta mala: %d", w.Code)
	}
	e.postForm(t, path, form)
	if page := body(e.get(t, path)); rows() != 1 || !strings.Contains(page, "internal/web") {
		t.Fatalf("guardar: %d filas", rows())
	}
	if page := body(e.get(t, "/ajustes/agentes/bot")); !strings.Contains(page, path) {
		t.Error("la página del agente no enlaza las reglas")
	}
	// Otro no las quita.
	e.sessionFor(t, eva.ID)
	e.postForm(t, path, url.Values{"quitar": {"si"}})
	if rows() != 1 {
		t.Fatal("quitó las reglas quien no responde por el agente")
	}
	e.sessionFor(t, ana.ID)
	e.postForm(t, path, url.Values{"quitar": {"si"}})
	if rows() != 0 {
		t.Fatal("no se quitaron")
	}
}
