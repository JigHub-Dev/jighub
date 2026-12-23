package web_test

import (
	"testing"

	"jighub/internal/store"
)

// Una que falla dice sobre qué @N salió bien por última vez, enseña lo que cambió y señala la máquina que viene fallando.
func TestTareasDiagnosticoDeUnFallo(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	lanzar := func(tx uint64, job string, code int) store.TaskRun {
		t.Helper()
		run, err := r.ejecutar(r.ana, tx)
		if err != nil {
			t.Fatal(err)
		}
		r.con(func() { r.jig.salidas[job] = code })
		r.tick()
		return r.run(run.ID)
	}
	if bien := lanzar(3, "j1", 0); bien.State != "ok" {
		t.Fatalf("estado: %s", bien.State)
	}
	r.con(func() { r.jig.tip = 4 })
	mal := lanzar(4, "j2", 1)
	if mal.State != "failed" {
		t.Fatalf("estado: %s", mal.State)
	}
	page := "/equipo/jig/tareas/ejecuciones/" + mal.ID.String()
	expect(t, r.get(t, page), 200, "Por qué pudo fallar", "fue sobre @3", "/equipo/jig/comparar/@3..@4")

	// Otra vez sobre @3, que ya salió bien: no es el código.
	otra := lanzar(3, "j3", 1)
	expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones/"+otra.ID.String()), 200, "el código no cambió")

	// Tres seguidas sin una buena en la misma máquina, de tareas distintas.
	runner, err := r.q.CreateRunner(r.ctx, store.CreateRunnerParams{OrgID: r.proj.OrgID, OwnerUserID: r.ana.ID, Name: "caja",
		Jkt: "clave-caja", PublicJwk: []byte(`{}`), MachineOs: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	r.sql(t, `UPDATE task_runs SET runner_id = $1, runner_name = 'caja' WHERE state = 'failed'`, runner.ID)
	r.sql(t, `INSERT INTO task_runs (project_id, task, tx, trigger_kind, state, runner_id, runner_name, started_at, finished_at)
		VALUES ($1, 'otra', 4, 'manual', 'lost', $2, 'caja', now() - interval '1 hour', now() - interval '1 hour')`, r.proj.ID, runner.ID)
	expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones/"+otra.ID.String()), 200, "llevaba 3 ejecuciones seguidas")
}
