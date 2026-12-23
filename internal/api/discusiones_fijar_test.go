package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Fijar una discusión es de quien mantiene, persona o agente; comentar no basta, ni haberla abierto, ni ser agente de otro.
func TestAPIFijarDiscusion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	svc := f.withCommunity()
	ctx := context.Background()
	for _, u := range []store.User{f.ana, f.bot} {
		id := u.ID
		if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &id, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.OpenDiscussion(ctx, community.NewDiscussion{Project: f.pub, Author: f.beto, Category: "general", Title: "De beto"}); err != nil {
		t.Fatal(err)
	}
	const one = "/api/v1/projects/acme/abierto/discussions/1"
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment)
	sin := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	author := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	for _, tok := range []string{sin, author, f.otroAgente(t)} {
		if code, obj, _ := f.send("PATCH", one, tok, `{"pinned":true}`); code != 403 {
			t.Fatalf("sin mantener no se fija: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("PATCH", one, bot, `{"pinned":true}`); code != 200 || obj["pinned"] != true {
		t.Fatalf("el agente que mantiene la fija: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", one, bot, `{"pinned":true}`); code != 200 || obj["pinned"] != true {
		t.Fatalf("repetir no falla: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PATCH", one, bot, `{"pinned":false}`); code != 200 || obj["pinned"] == true {
		t.Fatalf("soltar: %d %v", code, obj)
	}
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE action IN ('discussion.pin', 'discussion.unpin') AND actor_id = $1 AND actor_kind = 'agent'`, f.bot.ID).Scan(&n); err != nil || n != 2 {
		t.Fatalf("auditoría del agente: %d %v", n, err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE discussions SET hidden = true WHERE project_id = $1 AND number = 1`, f.pub.ID); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("PATCH", one, bot, `{"pinned":true}`); code != 404 {
		t.Fatalf("lo oculto el agente ni lo ve: %d %v", code, obj)
	}
}
