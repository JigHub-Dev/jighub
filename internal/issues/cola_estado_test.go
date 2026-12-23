package issues_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Lo que se guarda al renovar llega a quien lo tome si el plazo caduca: nadie tuvo que soltarlo.
func TestQueueSavedStateSurvivesExpiry(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	now := time.Now()
	e.svc.Now = func() time.Time { return now }
	if e.take(t, "uno") == nil {
		t.Fatal("había que dar uno")
	}
	state := issues.WorkState{Done: "la consulta", Remaining: "las pruebas", Where: "jig-07"}
	if _, err := e.svc.SaveTaken(ctx, e.cp, 1, e.taker(t, "dos"), state); !errors.Is(err, issues.ErrNotHolder) {
		t.Fatalf("lo de otro: %v", err)
	}
	if _, err := e.svc.SaveTaken(ctx, e.cp, 1, e.taker(t, "uno"), issues.WorkState{Done: strings.Repeat("a", 501)}); !errors.Is(err, issues.ErrQueueState) {
		t.Fatalf("largo: %v", err)
	}
	if _, err := e.svc.SaveTaken(ctx, e.cp, 1, e.taker(t, "uno"), state); err != nil {
		t.Fatal(err)
	}
	// Renovar sin decir nada no lo borra.
	if _, err := e.svc.RenewTaken(ctx, e.cp, 1, e.taker(t, "uno")); err != nil {
		t.Fatal(err)
	}
	items, err := e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 1 || items[0].Saved.Remaining != "las pruebas" {
		t.Fatalf("en la cola: %+v %v", items, err)
	}
	now = now.Add(issues.QueueLease + time.Minute)
	out := e.take(t, "dos")
	if out == nil || len(out.Attempts) != 1 {
		t.Fatalf("lo toma otro: %+v", out)
	}
	if a := out.Attempts[0]; a.Tried != "la consulta" || a.Remaining != "las pruebas" || a.Where != "jig-07" || a.Outcome != issues.AttemptExpired {
		t.Fatalf("el intento lleva lo guardado: %+v", a)
	}
	items, err = e.svc.Queue(ctx, e.cp)
	if err != nil || len(items) != 1 || !items[0].Saved.Empty() {
		t.Fatalf("la toma nueva empieza limpia: %+v %v", items, err)
	}
}

// Quitar la asignación a mano o sacarlo de la cola no pierde lo guardado: queda en un intento retirado, que no gasta.
func TestQueueSavedStateSurvivesRemoval(t *testing.T) {
	ctx := context.Background()
	remove := map[string]func(*testing.T, env, conv.Actor){
		"quitar la asignación": func(t *testing.T, e env, ana conv.Actor) {
			if err := e.svc.Unassign(ctx, e.cp, 1, ana, "uno"); err != nil {
				t.Fatal(err)
			}
		},
		"sacar de la cola y volver a ponerlo": func(t *testing.T, e env, ana conv.Actor) {
			if err := e.svc.Dequeue(ctx, e.cp, 1, ana); err != nil {
				t.Fatal(err)
			}
			if err := e.svc.Enqueue(ctx, e.cp, 1, e.ana.ID, 0); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, do := range remove {
		t.Run(name, func(t *testing.T) {
			e := setup(t)
			e.queued(t, 1)
			if e.take(t, "uno") == nil {
				t.Fatal("había que dar uno")
			}
			state := issues.WorkState{Done: "la consulta", Remaining: "las pruebas", Where: "jig-07"}
			if _, err := e.svc.SaveTaken(ctx, e.cp, 1, e.taker(t, "uno"), state); err != nil {
				t.Fatal(err)
			}
			do(t, e, conv.User(e.ana.ID, "ana"))
			items, err := e.svc.Queue(ctx, e.cp)
			if err != nil || len(items) != 1 || items[0].Holder != "" || !items[0].Saved.Empty() || items[0].Tries != 0 {
				t.Fatalf("libre, limpio y sin gastar intento: %+v %v", items, err)
			}
			out := e.take(t, "dos")
			if out == nil || len(out.Attempts) != 1 {
				t.Fatalf("lo toma otro: %+v", out)
			}
			if a := out.Attempts[0]; a.Agent != "uno" || a.Tried != "la consulta" || a.Remaining != "las pruebas" || a.Where != "jig-07" || a.Outcome != issues.AttemptRemoved {
				t.Fatalf("el intento lleva lo guardado: %+v", a)
			}
		})
	}
}

// Sin nada guardado, quitar la asignación no apunta ningún intento; con algo guardado, no estorba al borrado del issue.
func TestQueueSavedStateRemovalEdges(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 1)
	if e.take(t, "uno") == nil {
		t.Fatal("había que dar uno")
	}
	if err := e.svc.Unassign(ctx, e.cp, 1, conv.User(e.ana.ID, "ana"), "uno"); err != nil {
		t.Fatal(err)
	}
	if list, err := e.svc.Attempts(ctx, e.cp, 1); err != nil || len(list) != 0 {
		t.Fatalf("sin estado no hay intento: %+v %v", list, err)
	}
	if e.take(t, "dos") == nil {
		t.Fatal("había que volver a darlo")
	}
	if _, err := e.svc.SaveTaken(ctx, e.cp, 1, e.taker(t, "dos"), issues.WorkState{Done: "algo"}); err != nil {
		t.Fatal(err)
	}
	tag, err := e.pool.Exec(ctx, "DELETE FROM issues WHERE project_id = $1 AND number = 1", e.proj.ID)
	if err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("borrar el issue: %v %v", tag, err)
	}
}

// Al traspasar el proyecto, lo apuntado por quien pierde el issue no viaja; quien lo conserva sigue con lo suyo.
func TestQueueSavedStateDoesNotTravelToAnotherOrg(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	e.queued(t, 2)
	taken := map[string]int{}
	for _, agent := range []string{"uno", "dos"} {
		out := e.take(t, agent)
		if out == nil {
			t.Fatal("había que dar uno a " + agent)
		}
		taken[agent] = out.Issue.Number
		if _, err := e.svc.SaveTaken(ctx, e.cp, out.Issue.Number, e.taker(t, agent), issues.WorkState{Done: "lo de " + agent}); err != nil {
			t.Fatal(err)
		}
	}
	other, err := e.q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	// «uno» trabaja por la organización de origen: el traspaso se lo quita.
	if _, err := e.pool.Exec(ctx, "UPDATE issue_queue SET holder_owner = $1 WHERE holder = 'uno'", e.cp.OrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, "SELECT jighub_traspasar_proyecto($1, $2, $3, $4)", e.proj.ID, e.cp.OrgID, other.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	for agent, want := range map[string]struct{ holder, done string }{"uno": {"", ""}, "dos": {"dos", "lo de dos"}} {
		var holder, done string
		if err := e.pool.QueryRow(ctx, "SELECT q.holder, q.progress_done FROM issue_queue q JOIN issues i ON i.id = q.issue_id WHERE i.project_id = $1 AND i.number = $2",
			e.proj.ID, taken[agent]).Scan(&holder, &done); err != nil || holder != want.holder || done != want.done {
			t.Fatalf("lo de %s: %q %q %v", agent, holder, done, err)
		}
	}
	var attempts int
	if err := e.pool.QueryRow(ctx, "SELECT count(*) FROM issue_queue_attempts WHERE project_id = $1", e.proj.ID).Scan(&attempts); err != nil || attempts != 0 {
		t.Fatalf("no queda nada apuntado: %d %v", attempts, err)
	}
}
