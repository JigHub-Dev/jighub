package automations_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/issues"
	"jighub/internal/store"
)

var queuedWeekly = automations.RecurringInput{Title: "actualizar dependencias", Body: "todas", Every: "week", Weekdays: []int{1}, Hour: 9,
	Queue: true, Priority: "alta", Needs: []string{"go"}, Folders: []string{"internal/web/"}, Size: "grande", Level: "medio"}

func planWeekly() automations.RecurringInput {
	in := weekly
	in.Title = "repaso de pruebas inestables"
	in.Plan = []issues.PlanTask{
		{ID: "a", Title: "buscarlas", Labels: []string{"fallo"}, Queue: true},
		{ID: "b", Title: "arreglarlas", BlockedBy: []string{"a"}},
	}
	return in
}

// contributor es una persona que ordena la cola pero no manda en los ajustes.
func (e env) contributor(t *testing.T) authz.Actor {
	t.Helper()
	if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	return authz.ActorOf(e.beto)
}

func (e env) only(t *testing.T) automations.Recurring {
	t.Helper()
	list, err := e.svc.ListRecurring(context.Background(), authz.ActorOf(e.ana), e.cp)
	if err != nil || len(list) != 1 {
		t.Fatalf("lista: %v %v", list, err)
	}
	return list[0]
}

func (e env) queuedIssues(t *testing.T) int {
	t.Helper()
	return e.count(t, `SELECT count(*) FROM issue_queue WHERE project_id = $1`, e.p.ID)
}

func TestTrabajoSoloLoMandaUnaPersonaQueOrdenaLaCola(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	loose := queuedWeekly
	loose.Queue, loose.Priority, loose.Needs = false, "", nil
	if _, err := e.svc.CreateRecurring(ctx, authz.ActorOf(e.ana), e.cp, loose); !errors.Is(err, automations.ErrQueueFields) {
		t.Fatalf("carpetas sin cola: %v", err)
	}
	if _, err := e.svc.CreateRecurring(ctx, authz.ActorOf(e.beto), e.cp, queuedWeekly); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("sin rol: %v", err)
	}
	bot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "bot", DisplayName: "Bot", ResponsibleUserID: &e.ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: e.org.ID, ProjectID: e.p.ID, UserID: &bot.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	_, agent := e.pat(t, bot, "bot-ancho", nil, authz.ProjectRead, authz.ProjectSettings, authz.ProjectComment, authz.ProjectLand)
	for _, in := range []automations.RecurringInput{queuedWeekly, planWeekly()} {
		if _, err := e.svc.CreateRecurring(ctx, agent, e.cp, in); !errors.Is(err, automations.ErrPersonQueue) {
			t.Fatalf("un agente la creó: %v", err)
		}
	}
	person := e.contributor(t)
	if _, err := e.svc.CreateRecurring(ctx, person, e.cp, weekly); !errors.Is(err, automations.ErrForbidden) {
		t.Fatalf("sin ajustes, una que no es de cola: %v", err)
	}
	r := e.recur(t, person, queuedWeekly)
	// El agente la ve, pero no la toca ni la lanza.
	if got, err := e.svc.ListRecurring(ctx, agent, e.cp); err != nil || len(got) != 1 {
		t.Fatalf("el agente no la ve: %v %v", got, err)
	}
	if _, err := e.svc.SetRecurringEnabled(ctx, agent, e.cp, r.ID, false); !errors.Is(err, automations.ErrPersonQueue) {
		t.Fatalf("pausar: %v", err)
	}
	if _, err := e.svc.SetRecurringSkipIfOpen(ctx, agent, e.cp, r.ID, false); !errors.Is(err, automations.ErrPersonQueue) {
		t.Fatalf("ajustar: %v", err)
	}
	if err := e.svc.DeleteRecurring(ctx, agent, e.cp, r.ID); !errors.Is(err, automations.ErrPersonQueue) {
		t.Fatalf("borrar: %v", err)
	}
	if _, err := e.svc.LaunchRecurring(ctx, agent, e.cp, r.ID); !errors.Is(err, automations.ErrLaunchHuman) {
		t.Fatalf("lanzar: %v", err)
	}
	if err := e.svc.DeleteRecurring(ctx, person, e.cp, r.ID); err != nil {
		t.Fatal(err)
	}
}

func TestTrabajoCreaElIssueEnLaColaYNoAmontona(t *testing.T) {
	e := setup(t)
	e.recur(t, e.contributor(t), queuedWeekly)
	e.due(t)
	if got := e.tick(t); got != 1 || e.queuedIssues(t) != 1 {
		t.Fatalf("no entró en la cola: %d", got)
	}
	if n := e.count(t, `SELECT count(*) FROM issue_queue WHERE priority = 1 AND needs = '{go}' AND added_by = $1`, e.beto.ID); n != 1 {
		t.Fatal("prioridad, lo que pide o quién lo puso")
	}
	if n := e.count(t, `SELECT count(*) FROM issue_queue WHERE folders = '{internal/web}' AND size = 3 AND level = 2`); n != 1 {
		t.Fatal("carpetas, talla y nivel")
	}
	e.due(t)
	if got := e.tick(t); got != 0 || e.issues(t) != 1 {
		t.Fatalf("amontonó: %d", got)
	}
}

func TestTrabajoCreaElPlanEntero(t *testing.T) {
	e := setup(t)
	r := e.recur(t, authz.ActorOf(e.ana), planWeekly())
	if len(r.Plan) != 2 || len(r.Plan[0].Labels) != 1 || !r.Work() {
		t.Fatalf("guardado: %+v", r.Plan)
	}
	e.due(t)
	if got := e.tick(t); got != 1 || e.issues(t) != 3 || e.queuedIssues(t) != 1 {
		t.Fatalf("plan: %d %d", got, e.issues(t))
	}
	e.due(t)
	if got := e.tick(t); got != 0 || e.issues(t) != 3 {
		t.Fatalf("amontonó: %d", got)
	}
	// Hechas las tareas, la ejecución está acabada aunque el padre siga abierto.
	e.exec(t, `UPDATE issues SET state = 'closed', close_reason = 'resolved' WHERE project_id = $1 AND number <> $2`, e.p.ID, e.only(t).LastNumber)
	e.due(t)
	if got := e.tick(t); got != 1 || e.issues(t) != 6 {
		t.Fatalf("la siguiente: %d %d", got, e.issues(t))
	}
}

func TestTrabajoConTopeDeAbiertas(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	in := queuedWeekly
	always := false
	in.MaxOpen = 2
	if _, err := e.svc.CreateRecurring(ctx, authz.ActorOf(e.ana), e.cp, in); !errors.Is(err, automations.ErrMaxOpen) {
		t.Fatalf("tope sin abrir siempre: %v", err)
	}
	in.SkipIfOpen = &always
	e.recur(t, authz.ActorOf(e.ana), in)
	for _, want := range []int{1, 1, 0} {
		e.due(t)
		if got := e.tick(t); got != want {
			t.Fatalf("creó %d, se esperaba %d", got, want)
		}
	}
	if note := e.only(t).SkipNote(); !strings.Contains(note, "tope") {
		t.Fatalf("nota: %q", note)
	}
}

func TestTrabajoEsperaSinApagarseYDicePorQue(t *testing.T) {
	e := setup(t)
	e.recur(t, authz.ActorOf(e.ana), queuedWeekly)
	e.due(t)
	for _, c := range []struct{ on, off, hold string }{
		{`INSERT INTO project_halts (project_id, halted_by, reason) SELECT id, NULL, 'revisando' FROM projects`,
			`DELETE FROM project_halts`, automations.HoldHalted},
		{`INSERT INTO freeze_windows (project_id, starts_at, ends_at, reason) SELECT id, now() - interval '1 hour', now() + interval '1 hour', 'cierre' FROM projects`,
			`DELETE FROM freeze_windows`, automations.HoldFrozen},
		{`UPDATE projects SET archived_at = now()`, `UPDATE projects SET archived_at = NULL`, automations.HoldArchived},
	} {
		e.exec(t, c.on)
		if got := e.tick(t); got != 0 || e.issues(t) != 0 {
			t.Fatalf("%s: creó %d", c.hold, got)
		}
		if r := e.only(t); !r.Enabled || r.Hold != c.hold || r.NextAt.After(time.Now()) {
			t.Fatalf("%s: %+v", c.hold, r)
		}
		e.exec(t, c.off)
	}
	if got := e.tick(t); got != 1 || e.issues(t) != 1 {
		t.Fatalf("al levantarse recupera una: %d", got)
	}
}

func TestTrabajoSeApagaSiQuienLoPusoYaNoOrdenaLaCola(t *testing.T) {
	e := setup(t)
	e.recur(t, e.contributor(t), queuedWeekly)
	if err := e.q.UpsertOrgMember(context.Background(), store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.beto.ID, Role: "reader"}); err != nil {
		t.Fatal(err)
	}
	e.due(t)
	if got := e.tick(t); got != 0 || e.issues(t) != 0 {
		t.Fatalf("actuó: %d", got)
	}
	e.offFor(t, automations.ReasonOwner)
}

func TestLanzarAhoraNoMueveElHorarioNiAmontona(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	ana := authz.ActorOf(e.ana)
	r := e.recur(t, ana, queuedWeekly)
	n, err := e.svc.LaunchRecurring(ctx, ana, e.cp, r.ID)
	if err != nil || n == 0 || e.queuedIssues(t) != 1 {
		t.Fatalf("lanzar: %d %v", n, err)
	}
	if got := e.only(t); got.LastNumber != n || !got.NextAt.Equal(r.NextAt) {
		t.Fatalf("movió el horario: %+v", got)
	}
	if _, err := e.svc.LaunchRecurring(ctx, ana, e.cp, r.ID); !errors.Is(err, automations.ErrNotNow) {
		t.Fatalf("amontonó: %v", err)
	}
}
