package issues_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/labels"
)

func examplePlan() issues.PlanInput {
	return issues.PlanInput{Title: "Exportar a PDF", Labels: []string{"mejora"}, Tasks: []issues.PlanTask{
		{ID: "motor", Title: "Generar el PDF", Labels: []string{"bug"}, Queue: true},
		{ID: "boton", Title: "Botón", BlockedBy: []string{"motor"}, Queue: true, Priority: "alta"},
		{ID: "ayuda", Title: "Documentarlo", BlockedBy: []string{"boton"}},
		{ID: "prueba", Title: "Probarlo", Queue: true},
	}}
}

func TestCreatePlanEntersWholeAndShowsProgress(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	plan, err := e.svc.CreatePlan(ctx, e.cp, ana, examplePlan())
	if err != nil {
		t.Fatal(err)
	}
	want := []issues.PlanIssue{{ID: "motor", Number: 2, Queued: true}, {ID: "boton", Number: 3, Queued: true}, {ID: "ayuda", Number: 4}, {ID: "prueba", Number: 5, Queued: true}}
	if plan.Parent != 1 || !slices.Equal(plan.Tasks, want) {
		t.Fatalf("plan = %+v", plan)
	}
	rel, err := e.svc.Relations(ctx, e.cp, 1)
	if err != nil || len(rel.Children) != 4 || rel.Children[0].Number != 2 || rel.Children[3].Number != 5 {
		t.Fatalf("hijos en el orden del plan: %+v %v", rel.Children, err)
	}
	button, err := e.svc.Load(ctx, e.cp, 3)
	if err != nil || button.Parent != 1 || !button.Blocked() {
		t.Fatalf("el botón: %+v %v", button, err)
	}
	first, err := e.svc.Load(ctx, e.cp, 2)
	if err != nil || len(first.Labels) != 1 || first.Labels[0].Name != "bug" {
		t.Fatalf("etiquetas: %+v %v", first.Labels, err)
	}
	if kinds := eventKinds(t, e, 3); !slices.Contains(kinds, "sub_added") || !slices.Contains(kinds, "dep_added") {
		t.Fatalf("la historia del issue: %v", kinds)
	}

	// La de prioridad alta está bloqueada: sale la primera del plan y luego la otra libre.
	if got := e.take(t, "agente-1"); got == nil || got.Issue.Number != 2 {
		t.Fatalf("sale primero el motor: %+v", got)
	}
	if got := e.take(t, "agente-2"); got == nil || got.Issue.Number != 5 {
		t.Fatalf("lo bloqueado no se reparte: %+v", got)
	}
	g, err := e.svc.Progress(ctx, e.cp, 1, true)
	if err != nil || g.Total != 4 || g.Doing != 2 || g.Blocked != 2 || g.Steps[0].Agent != "agente-1" {
		t.Fatalf("avance = %+v %v", g, err)
	}
	// Sin ver la cola, lo tomado no se distingue.
	if g, err = e.svc.Progress(ctx, e.cp, 1, false); err != nil || g.Doing != 0 || g.Pending != 2 || g.Blocked != 2 || g.Steps[0].Agent != "" {
		t.Fatalf("avance de fuera = %+v %v", g, err)
	}
	if err := e.svc.Close(ctx, e.cp, 2, ana, issues.Resolved, 0); err != nil {
		t.Fatal(err)
	}
	// El @N lo pone el cierre por un cambio del tronco (cierres_test.go); Close es el de a mano.
	if _, err := e.pool.Exec(ctx, "UPDATE issues SET closed_by_tx = 7 WHERE project_id = $1 AND number = 2", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Close(ctx, e.cp, 5, ana, issues.NotPlanned, 0); err != nil {
		t.Fatal(err)
	}
	g, err = e.svc.Progress(ctx, e.cp, 1, true)
	if err != nil || g.Done != 1 || g.Discarded != 1 || g.Pending != 1 || g.Blocked != 1 || g.Steps[0].ClosedByTx != 7 {
		t.Fatalf("tras cerrar = %+v %v", g, err)
	}
}

func TestCreatePlanIsAllOrNothing(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := conv.User(e.ana.ID, "ana")
	bot := conv.Actor{Kind: "agent", UserID: &e.bot.ID, Name: "robot"}
	nothing := func(what string) {
		t.Helper()
		if _, err := e.svc.Get(ctx, e.cp, 1); !errors.Is(err, issues.ErrNotFound) {
			t.Fatalf("%s: quedó algo creado (%v)", what, err)
		}
	}

	if _, err := e.svc.CreatePlan(ctx, e.cp, bot, examplePlan()); !errors.Is(err, issues.ErrQueuePerson) {
		t.Fatalf("un agente no llena la cola: %v", err)
	}
	nothing("cola")

	in := examplePlan()
	in.Tasks[3].Labels = []string{"no-existe"}
	if _, err := e.svc.CreatePlan(ctx, e.cp, ana, in); !errors.Is(err, labels.ErrNotFound) {
		t.Fatalf("etiqueta que no existe: %v", err)
	}
	nothing("etiqueta")

	in = examplePlan()
	missing := uuid.New()
	in.MilestoneID = &missing
	if _, err := e.svc.CreatePlan(ctx, e.cp, ana, in); !errors.Is(err, issues.ErrMilestone) {
		t.Fatalf("hito que no existe: %v", err)
	}
	nothing("hito")

	// El freno de siempre: un agente abre 10 al día; el plan de 11 no deja ni el primero.
	e.conv.Meter = &accounts.TextLimit{}
	big := issues.PlanInput{Title: "Grande"}
	for _, id := range []string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"} {
		big.Tasks = append(big.Tasks, issues.PlanTask{ID: id, Title: id})
	}
	var limit *accounts.Error
	if _, err := e.svc.CreatePlan(ctx, e.cp, bot, big); !errors.As(err, &limit) || limit.Kind != accounts.KindRate {
		t.Fatalf("el tope diario del agente: %v", err)
	}
	nothing("tope")
	big.Tasks = big.Tasks[:9]
	if plan, err := e.svc.CreatePlan(ctx, e.cp, bot, big); err != nil || plan.Parent != 1 {
		t.Fatalf("lo que cabe entra, desde el número 1: %+v %v", plan, err)
	}
}
