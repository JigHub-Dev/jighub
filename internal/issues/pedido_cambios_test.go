package issues_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// sees es el contexto de quien lee esos proyectos y es miembro de los que van en member.
func sees(member bool, readable ...uuid.UUID) context.Context {
	can := func(_ context.Context, id uuid.UUID) bool { return slices.Contains(readable, id) }
	ctx := conv.WithReadable(context.Background(), can)
	if member {
		ctx = conv.WithMember(ctx, can)
	}
	return ctx
}

func (e env) sync(t *testing.T, tip uint64) {
	t.Helper()
	if err := e.svc.Reconcile(context.Background(), e.proj, e.cp, issues.Verde{Pruebas: jigd.PruebasNadie, Tip: tip}); err != nil {
		t.Fatal(err)
	}
}

// Los cambios de un pedido son los que dicen arreglar una de sus tareas o salen de ella, no los que solo la nombran de paso; los
// de un proyecto que no se lee no salen, y los que además arreglan algo de fuera se avisan.
func TestPedidoCambiosSoloLosDeSusTareasQueSeLeen(t *testing.T) {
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
	}{{e.cp, "Pedido"}, {e.cp, "Ajeno al pedido"}, {other, "Parte reservada"}} {
		if _, err := e.svc.Create(ctx, x.p, ana, issues.CreateInput{Title: x.title}); err != nil {
			t.Fatal(err)
		}
	}
	all := sees(true, e.proj.ID, p2.ID)
	if err := e.svc.Relate(all, e.cp, 1, ana, issues.RelSubIssue, other, 1); err != nil {
		t.Fatal(err)
	}
	e.land(t, 1, "land", "fixes #1, fixes #2", "", nil)
	e.land(t, 2, "land", "como en #1", "otra cosa", nil)
	e.land(t, 3, "land", "de paso", "issue #1: repasar", nil)
	e.sync(t, 3)
	// Un cambio del proyecto reservado que dice arreglar el pedido mismo y la parte reservada.
	if _, err := e.pool.Exec(ctx, `INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel) VALUES ($1, $1, 1, 7, 'fixes'), ($1, $2, 1, 7, 'fixes')`, p2.ID, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	read := func(ctx context.Context) (txs []uint64, x issues.PedidoChanges) {
		t.Helper()
		x, err := e.svc.PedidoChanges(ctx, e.cp, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range x.Changes {
			txs = append(txs, c.Tx)
		}
		slices.Sort(txs)
		return txs, x
	}

	if txs, x := read(all); !slices.Equal(txs, []uint64{1, 3, 7}) || len(x.Tree.Flat()) != 1 {
		t.Fatalf("quien lee los dos: %v %+v", txs, x.Tree)
	}
	txs, half := read(sees(true, e.proj.ID))
	if !slices.Equal(txs, []uint64{1, 3}) || len(half.Tree.Flat()) != 0 {
		t.Fatalf("quien no lee el otro: %v %+v", txs, half.Tree)
	}
	for _, c := range half.Changes {
		if c.Shared != (c.Tx == 1) || c.Claims != (c.Tx == 1) {
			t.Fatalf("de fuera o solo por la tarea: %+v", c)
		}
	}
}
