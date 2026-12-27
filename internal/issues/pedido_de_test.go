package issues_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// De muchas cosas a la vez: el pedido de issue es el de arriba del árbol que quien mira alcanza a ver, y un @N sin issue cae en
// el mismo pedido automático que da la lista de pedidos.
func TestPedidoDeMuchasCosas(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	p2, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.proj.OrgID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	other := conv.Project{ID: p2.ID, OrgID: e.cp.OrgID, OrgSlug: e.cp.OrgSlug, Slug: "secreto"}
	for _, x := range []struct {
		p     conv.Project
		title string
	}{{e.cp, "Grupo"}, {e.cp, "Parte"}, {e.cp, "Suelto"}, {other, "Plan reservado"}, {e.cp, "Parte de lo reservado"}} {
		if _, err := e.svc.Create(ctx, x.p, ana, issues.CreateInput{Title: x.title}); err != nil {
			t.Fatal(err)
		}
	}
	all := sees(true, e.proj.ID, p2.ID)
	if err := e.svc.SetParent(all, e.cp, 2, ana, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Relate(all, other, 1, ana, issues.RelSubIssue, e.cp, 4); err != nil {
		t.Fatal(err)
	}
	// @1 arregla la parte; @2 solo la nombra de paso; @3 arregla el suelto; @4 es de otro agente.
	start := time.Date(2026, 1, 1, 8, 0, 0, 0, time.UTC)
	human := "ana"
	for i, l := range []struct{ agent, task, motive string }{
		{"web", "la web", "fixes #2"}, {"web/pieza-1", "una pieza", "como en #2"}, {"web", "más", "fixes #3"}, {"movil", "el móvil", "nada"},
	} {
		tx := int64(i + 1)
		if err := e.q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: e.proj.ID, Tx: tx, Parent: tx - 1, Kind: "land", Human: &human, Agent: l.agent,
			Task: l.task, Motive: l.motive, Files: 1, LandedAt: pgtype.Timestamptz{Time: start.Add(time.Duration(i) * time.Minute), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel)
		VALUES ($1, $1, 2, 1, 'fixes'), ($1, $1, 2, 2, 'refs'), ($1, $1, 3, 3, 'fixes')`, e.proj.ID); err != nil {
		t.Fatal(err)
	}

	mine := e.cp.ID
	things := []issues.About{{Project: mine, Issue: 2}, {Project: mine, Issue: 3}, {Project: mine, Issue: 4}, {Project: mine, Change: 1},
		{Project: mine, Change: 2}, {Project: mine, Change: 3}, {Project: mine, Change: 4}, {Project: mine, Change: 99}}
	ask := func(readable map[uuid.UUID]issues.Readable) []string {
		t.Helper()
		got, err := issues.RequestsOf(ctx, e.q, readable, things)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range got {
			switch {
			case r == nil:
				out = append(out, "")
			case r.Issue > 0:
				out = append(out, r.Title+" #")
			default:
				out = append(out, r.Title+" @"+string(rune('0'+r.Change)))
			}
		}
		return out
	}
	mineOnly := map[uuid.UUID]issues.Readable{mine: {Project: e.cp}}
	both := map[uuid.UUID]issues.Readable{mine: {Project: e.cp}, p2.ID: {Project: other}}

	// Lo que no es de un árbol no es pedido de issue: el suelto queda vacío y su @3 cae en el automático de su conversación.
	want := []string{"Grupo #", "", "", "Grupo #", "la web @1", "la web @1", "el móvil @4", ""}
	check := func(who string, got, want []string) {
		t.Helper()
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("%s, %+v: %q, quería %q", who, things[i], got[i], want[i])
			}
		}
	}
	check("sin leer el reservado", ask(mineOnly), want)
	want[2] = "Plan reservado #"
	check("leyendo los dos", ask(both), want)
	check("con los issues apagados", ask(map[uuid.UUID]issues.Readable{mine: {Project: e.cp, IssuesOff: true}}),
		[]string{"", "", "", "la web @1", "la web @1", "la web @1", "el móvil @4", ""})

	// El automático es el mismo de la lista de pedidos.
	list, err := e.svc.AutoRequests(ctx, e.cp, uuid.Nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list.Requests {
		for _, c := range r.Changes {
			got, err := issues.RequestsOf(ctx, e.q, map[uuid.UUID]issues.Readable{mine: {Project: e.cp, IssuesOff: true}}, []issues.About{{Project: mine, Change: c.Tx}})
			if err != nil || got[0] == nil || got[0].Change != r.ID || got[0].Title != r.Title {
				t.Errorf("@%d: %+v (%v), en la lista es @%d %q", c.Tx, got[0], err, r.ID, r.Title)
			}
		}
	}
}
