package web_test

import (
	"encoding/json"
	"slices"
	"testing"

	"jighub/internal/store"
	"jighub/internal/tasks"
)

// Sin máquina, lo que corre solo no llega a crearse: la página lo dice, y deja de decirlo al registrar una.
func TestTareasSinMaquinaLoAutomaticoSeDice(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "on": []any{"land"}})
	const why = "no tiene ninguna máquina registrada"
	expect(t, r.get(t, "/equipo/jig/tareas"), 200, why, "jig runner login")
	m, err := r.q.CreateRunner(r.ctx, store.CreateRunnerParams{OrgID: r.proj.OrgID, OwnerUserID: r.ana.ID, Name: "taller", Jkt: "jkt-taller", PublicJwk: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.q.AddRunnerProject(r.ctx, store.AddRunnerProjectParams{RunnerID: m.ID, ProjectID: r.proj.ID, AddedBy: &r.ana.ID}); err != nil {
		t.Fatal(err)
	}
	unseen(t, expect(t, r.get(t, "/equipo/jig/tareas"), 200), why)
}

// Una que ya está en la cola de jig dice qué máquina falta: ninguna registrada, o registrada y sin conectar.
func TestTareasDiceQueMaquinaFalta(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "runs_on": []any{"linux"}})
	run := r.lanzar(r.ana, "revisar")
	why := func() tasks.Wait {
		t.Helper()
		w, err := r.srv.TaskRuns().Why(r.ctx, r.proj, r.run(run.ID))
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	if w := why(); w.Code != tasks.WaitMachines || !slices.Equal(w.Labels, []string{"jig-tasks", "linux"}) {
		t.Fatalf("sin máquinas: %+v", w)
	}
	expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones/"+run.ID.String()), 200, "El proyecto no tiene ninguna máquina")

	m, err := r.q.CreateRunner(r.ctx, store.CreateRunnerParams{OrgID: r.proj.OrgID, OwnerUserID: r.ana.ID, Name: "taller", Jkt: "jkt-taller", PublicJwk: json.RawMessage(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.q.AddRunnerProject(r.ctx, store.AddRunnerProjectParams{RunnerID: m.ID, ProjectID: r.proj.ID, AddedBy: &r.ana.ID}); err != nil {
		t.Fatal(err)
	}
	if w := why(); w.Code != tasks.WaitOffline {
		t.Fatalf("sin conectar: %+v", w)
	}

	r.acaba(run, 0)
	if w := why(); w.Code != "" {
		t.Fatalf("una que terminó no espera nada: %+v", w)
	}
}
