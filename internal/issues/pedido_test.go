package issues_test

import (
	"context"
	"slices"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

func (e env) pedido(t *testing.T, ctx context.Context, number int) issues.Pedido {
	t.Helper()
	got, err := e.svc.Pedido(ctx, e.cp, number, e.ana.ID)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func taskStates(x issues.Pedido) map[int]string {
	out := map[int]string{}
	for _, task := range x.Tasks {
		out[task.Number] = task.State + " " + task.Why
	}
	return out
}

// Cada tarea dice en qué va por lo que hay en la cola, las preguntas y los bloqueos; quien no es miembro no ve nada de eso.
func TestPedidoDiceEnQueVaCadaTarea(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	if _, err := e.svc.CreatePlan(ctx, e.cp, ana, issues.PlanInput{Title: "Pedido", Tasks: []issues.PlanTask{
		{ID: "a", Title: "Tomada", Queue: true},
		{ID: "b", Title: "Sin intentos", Queue: true},
		{ID: "c", Title: "Con pregunta"},
		{ID: "d", Title: "Espera a la anterior", BlockedBy: []string{"c"}},
		{ID: "e", Title: "Hecha"},
	}}); err != nil {
		t.Fatal(err)
	}
	if got := e.take(t, "agente-1"); got == nil || got.Issue.Number != 2 {
		t.Fatalf("toma: %+v", got)
	}
	if _, err := e.pool.Exec(ctx, "UPDATE issue_queue SET tries = 99 WHERE issue_id = (SELECT id FROM issues WHERE project_id = $1 AND number = 3)", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Ask(ctx, e.cp, e.taker(t, "agente-2"), issues.AskInput{Text: "¿Cuál?", Issue: 4, Blocked: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(ctx, e.cp, 6, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}

	got := e.pedido(t, sees(true, e.proj.ID), 1)
	want := map[int]string{2: "in_progress ", 3: "waiting_person exhausted", 4: "waiting_person question", 5: "pending blocked", 6: "done "}
	if states := taskStates(got); len(states) != len(want) || states[2] != want[2] || states[3] != want[3] || states[4] != want[4] || states[5] != want[5] || states[6] != want[6] {
		t.Fatalf("tareas: %v", states)
	}
	if c := got.Counts(); c != (issues.PedidoCounts{Total: 5, Done: 1, InProgress: 1, Waiting: 2, Pending: 1}) || got.Status() != issues.StepWaiting {
		t.Fatalf("cuentas: %+v %s", c, got.Status())
	}
	if len(got.Working) != 1 || got.Working[0].Agent != "agente-1" || got.Working[0].Number != 2 || len(got.Questions) != 1 || got.LastMovedAt.IsZero() {
		t.Fatalf("quién y preguntas: %+v %+v %v", got.Working, got.Questions, got.LastMovedAt)
	}

	outside := e.pedido(t, sees(false, e.proj.ID), 1)
	if outside.Member || len(outside.Working) != 0 || len(outside.Questions) != 0 || outside.Counts().InProgress != 0 || outside.Counts().Waiting != 0 {
		t.Fatalf("quien no es miembro ve cola o preguntas: %+v %+v %+v", outside.Counts(), outside.Working, outside.Questions)
	}
	for _, task := range outside.Tasks {
		if task.Agent != "" || task.Line != "" {
			t.Fatalf("quien no es miembro ve agentes: %+v", task)
		}
	}
}

// Lo visto queda visto; lo que entra después, también una reversión de lo ya visto, vuelve a quedar por ver.
func TestPedidoDarPorVisto(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if _, err := e.svc.Create(ctx, e.cp, conv.User(e.ana.ID, "ana"), issues.CreateInput{Title: "Pedido"}); err != nil {
		t.Fatal(err)
	}
	e.land(t, 1, "land", "fixes #1", "", nil)
	e.land(t, 2, "land", "más", "issue #1: repasar", nil)
	e.sync(t, 2)
	viewer := sees(true, e.proj.ID)
	first := e.pedido(t, viewer, 1)
	if len(first.Changes) != 2 || first.Unseen() != 2 {
		t.Fatalf("de salida: %+v", first.Changes)
	}
	for range 2 { // repetirlo no falla
		if _, err := e.svc.MarkChangesSeen(viewer, e.cp.ID, e.ana.ID, first.Changes); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.pedido(t, viewer, 1).Unseen(); n != 0 {
		t.Fatalf("tras verlos: %d por ver", n)
	}
	if other, err := e.svc.Pedido(viewer, e.cp, 1, e.bot.ID); err != nil || other.Unseen() != 2 {
		t.Fatalf("lo visto por una persona no es visto por otra: %v", err)
	}
	of := int64(1)
	e.land(t, 3, "revert", "revierte @1", "", &of)
	e.land(t, 4, "land", "fixes #1", "", nil)
	e.sync(t, 4)
	after := e.pedido(t, viewer, 1)
	var unseen []uint64
	for _, c := range after.Changes {
		if !c.Seen {
			unseen = append(unseen, c.Tx)
		}
		if c.Tx == 1 && c.RevertedBy != 3 {
			t.Fatalf("@1 sin su reversión: %+v", c)
		}
	}
	if !slices.Equal(unseen, []uint64{1, 4}) {
		t.Fatalf("por ver: %v", unseen)
	}
}

// Un cambio de un proyecto que quien pide no lee ni se marca ni se cuenta, aunque venga en la selección.
func TestDarPorVistoSoloLoQueSeLee(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	other, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: e.cp.OrgID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	hidden := conv.Project{ID: other.ID, OrgID: e.cp.OrgID, OrgSlug: e.cp.OrgSlug, Slug: other.Slug}
	changes := []issues.PedidoChange{{Project: e.cp, Tx: 1}, {Project: hidden, Tx: 1}}
	if n, err := e.svc.MarkChangesSeen(sees(true, e.proj.ID), e.cp.ID, e.ana.ID, changes); err != nil || n != 1 {
		t.Fatalf("sin leer el otro proyecto: %d marcados, %v", n, err)
	}
	// Leyendo ya los dos, el que no se leía sigue por ver.
	if left, err := e.svc.CountUnseen(sees(true, e.proj.ID, other.ID), e.ana.ID, changes); err != nil || left != 1 {
		t.Fatalf("quedan por ver: %d, %v", left, err)
	}
}
