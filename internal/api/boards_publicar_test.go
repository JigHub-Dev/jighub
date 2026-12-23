package api_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/boards"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// Publicar un tablero pide el permiso de publicar en el token y que quien responde sea dueño de la organización.
func TestTablerosPublicarConToken(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	c := conv.New(f.pool, f.q)
	l := labels.New(f.q, c)
	svc := boards.New(f.pool, f.q, issues.New(f.pool, f.q, c, l), l)
	f.a.SetBoards(api.BoardTools{Boards: svc, Access: boards.Access{Authz: authz.New(f.q)}})
	member := func(u store.User, role string) {
		t.Helper()
		if err := f.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: f.org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
	}
	member(f.ana, "owner")
	member(f.beto, "maintainer")
	member(f.bot, "maintainer")
	ajeno, err := f.acc.CreateAgent(ctx, f.caller(f.beto), accounts.AgentInput{Handle: "codex-beto"})
	if err != nil {
		t.Fatal(err)
	}
	member(ajeno, "maintainer")
	sin := []authz.Action{authz.OrgRead, authz.OrgProjectCreate}
	con := append(slices.Clone(sin), authz.ProjectVisibility)

	pide := func(want int, method, path, tok, body string) {
		t.Helper()
		code, obj, _ := f.send(method, "/api/v1/orgs/acme/boards"+path, tok, body)
		if code != want {
			t.Fatalf("%s %s: %d %v, esperaba %d", method, path, code, obj, want)
		}
	}
	const publico = `{"visibility":"public"}`
	pide(201, "POST", "", f.token(t, f.ana, f.ana, sin...), `{"title":"Camino"}`)

	// sin el permiso de publicar, ni la dueña ni su agente
	pide(403, "PATCH", "/1", f.token(t, f.ana, f.ana, sin...), publico)
	pide(403, "PATCH", "/1", f.token(t, f.bot, f.ana, sin...), publico)
	pide(403, "POST", "", f.token(t, f.bot, f.ana, sin...), `{"title":"Otro","visibility":"public"}`)
	// con él, quien no es dueño de la organización tampoco, ni su agente
	pide(403, "PATCH", "/1", f.token(t, f.beto, f.beto, con...), publico)
	pide(403, "PATCH", "/1", f.token(t, ajeno, f.beto, con...), publico)

	pide(200, "PATCH", "/1", f.token(t, f.bot, f.ana, con...), publico)
	pide(201, "POST", "", f.token(t, f.ana, f.ana, con...), `{"title":"Abierto","visibility":"public"}`)

	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action = 'board.published' AND actor_id = $1 AND actor_kind = 'agent'`, f.bot.ID).Scan(&n); err != nil || n != 1 {
		t.Fatalf("auditoría del agente: %d %v", n, err)
	}
	// Las dueñas lo saben (por el agente y por la creación hecha con token); quien no lo es, no.
	for _, w := range []struct {
		who  store.User
		want int
	}{{f.ana, 2}, {f.beto, 0}} {
		if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM notifications WHERE kind = 'visibilidad' AND user_id = $1`, w.who.ID).Scan(&n); err != nil || n != w.want {
			t.Fatalf("avisos de %s: %d %v, esperaba %d", w.who.Handle, n, err, w.want)
		}
	}
}
