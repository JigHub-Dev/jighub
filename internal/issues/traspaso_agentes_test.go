package issues_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Al traspasar el proyecto, los agentes de la organización de origen dejan de estar asignados a lo abierto y la cola vuelve a
// repartirlo. Las personas y lo cerrado no se tocan.
func TestTransferUnassignsAgentsOfTheOrigin(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	bot, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "enjambre", DisplayName: "Enjambre"})
	if err != nil {
		t.Fatal(err)
	}
	exec("UPDATE users SET kind = 'agent', responsible_org_id = $1 WHERE id = $2", e.cp.OrgID, bot.ID)

	e.queued(t, 4) // #1 lo toma el agente; #2 se le asigna a mano; #3 es de ana; #4 se cierra con él asignado
	taker, err := e.svc.QueueTaker(ctx, conv.Actor{Kind: "agent", UserID: &bot.ID, Name: "enjambre"}, e.cp.OrgID, "")
	if err != nil {
		t.Fatal(err)
	}
	out, err := e.svc.Take(ctx, e.cp, taker)
	if err != nil || out == nil || out.Issue.Number != 1 {
		t.Fatalf("tomar: %+v %v", out, err)
	}
	for number, name := range map[int]string{2: "enjambre", 3: "ana", 4: "enjambre"} {
		if err := e.svc.Assign(ctx, e.cp, number, ana, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.Close(ctx, e.cp, 4, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	e.propose(t, e.proj.ID, 1, e.ana, "Cambio", false)
	exec("INSERT INTO proposal_assignees (project_id, number, name, kind, user_id, assigned_by) VALUES ($1, 1, 'enjambre', 'agent', $2, 'ana')", e.proj.ID, bot.ID)
	exec("INSERT INTO proposal_review_requests (project_id, number, user_id) VALUES ($1, 1, $2)", e.proj.ID, bot.ID)
	exec(`INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_name)
		VALUES ($1, 7, 'enjambre', 'agent', $2, 'system', 'jighub')`, e.proj.ID, bot.ID)

	other, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	exec("SELECT jighub_traspasar_proyecto($1, $2, $3, $4)", e.proj.ID, e.cp.OrgID, other.ID, e.ana.ID)

	for number, want := range map[int]string{1: "", 2: "", 3: "ana", 4: "enjambre"} {
		var got string
		if err := e.pool.QueryRow(ctx, `SELECT coalesce(string_agg(a.name, ','), '') FROM issues i LEFT JOIN issue_assignees a ON a.issue_id = i.id
			WHERE i.project_id = $1 AND i.number = $2`, e.proj.ID, number).Scan(&got); err != nil || got != want {
			t.Fatalf("asignados de #%d: %q %v", number, got, err)
		}
	}
	for query, want := range map[string]int{
		"SELECT count(*) FROM conv_events WHERE project_id = $1 AND subject_kind = 'issue' AND kind = 'unassigned'":    2,
		"SELECT count(*) FROM conv_events WHERE project_id = $1 AND subject_kind = 'proposal' AND kind = 'unassigned'": 1,
		"SELECT count(*) FROM proposal_assignees WHERE project_id = $1":                                                0,
		"SELECT count(*) FROM proposal_review_requests WHERE project_id = $1":                                          0,
		"SELECT count(*) FROM review_requests WHERE project_id = $1 AND state = 'withdrawn'":                           1,
	} {
		var n int
		if err := e.pool.QueryRow(ctx, query, e.proj.ID).Scan(&n); err != nil || n != want {
			t.Fatalf("%s = %d (quería %d) %v", query, n, want, err)
		}
	}
	// La organización nueva puede tomar lo que el agente de antes tenía.
	after := conv.Project{ID: e.proj.ID, OrgID: other.ID, OrgSlug: "otra", Slug: e.proj.Slug}
	next, err := e.svc.Take(ctx, after, e.taker(t, "relevo"))
	if err != nil || next == nil || next.Issue.Number != 1 {
		t.Fatalf("la cola no lo vuelve a dar: %+v %v", next, err)
	}
}
