package web_test

import (
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tasks"
)

// lanzar pide a mano la tarea en nombre de u, sobre @3.
func (r *revision) lanzar(u store.User, tarea string) store.TaskRun {
	r.t.Helper()
	run, err := r.srv.TaskRuns().Run(r.ctx, tasks.Request{Project: r.proj, Actor: authz.ActorOf(u), Name: u.Handle, Task: tarea, Tx: 3})
	if err != nil {
		r.t.Fatal(err)
	}
	return r.run(run.ID)
}

// acaba hace que jig dé por terminado el trabajo de la ejecución y da una vuelta del reloj.
func (r *revision) acaba(run store.TaskRun, code int) {
	r.t.Helper()
	job := r.run(run.ID).JobID
	if job == "" {
		r.t.Fatalf("la ejecución de %s no estaba enviada", run.Task)
	}
	r.con(func() { r.jig.salidas[job] = code })
	r.tick()
}

// La segunda del grupo espera en jighub, sale cuando la primera termina y la base no deja que dos tengan el turno.
func TestTareasGrupoUnaALaVez(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "concurrency": "uno"})
	r.con(func() { r.jig.otras["publicar"] = map[string]any{"run": "true", "concurrency": "uno"} })
	first := r.lanzar(r.ana, "revisar")
	second := r.lanzar(r.ana, "publicar")
	if first.JobID == "" || second.JobID != "" || second.DispatchedAt.Valid || len(r.jig.submits) != 1 {
		t.Fatalf("turno: %q %q %v", first.JobID, second.JobID, r.jig.submits)
	}
	expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones/"+second.ID.String()), 200, "Espera su turno en el grupo «uno»", first.ID.String())
	r.tick()
	if len(r.jig.submits) != 1 {
		t.Fatalf("el reloj se saltó el turno: %v", r.jig.submits)
	}
	if _, err := r.pl.Exec(r.ctx, `UPDATE task_runs SET dispatched_at = now() WHERE id = $1`, second.ID); err == nil {
		t.Fatal("la base dejó dos con el turno del mismo grupo")
	}
	r.acaba(first, 0)
	if got := r.run(second.ID); got.JobID == "" {
		t.Fatalf("no salió al terminar la primera: %+v", got)
	}
}

// Sin `concurrency`, el grupo de un despliegue es su entorno; y cancelar la que tiene el turno deja salir a la siguiente.
func TestTareasGrupoDelEntorno(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "environment": "pruebas"})
	r.con(func() { r.jig.otras["publicar"] = map[string]any{"run": "true", "environment": "pruebas"} })
	first := r.lanzar(r.ana, "revisar")
	second := r.lanzar(r.ana, "publicar")
	if second.ConcurrencyGroup != "pruebas" || second.JobID != "" {
		t.Fatalf("grupo por omisión: %+v", second)
	}
	if err := r.srv.TaskRuns().Cancel(r.ctx, r.proj, authz.ActorOf(r.ana), "203.0.113.1", first.ID); err != nil {
		t.Fatal(err)
	}
	if got := r.run(second.ID); got.JobID == "" {
		t.Fatalf("no salió al cancelar la primera: %+v", got)
	}
}

// replace_waiting cancela a la que esperaba, pero nunca a una que quien pide no podría cancelar.
func TestTareasGrupoSustituye(t *testing.T) {
	table := map[string]any{"run": "true", "concurrency": "uno", "replace_waiting": true}
	r := newRevision(t, table)
	bea := r.colaboradora()
	holder := r.lanzar(r.ana, "revisar")
	deAna := r.lanzar(r.ana, "revisar")
	deBea := r.lanzar(bea, "revisar")
	if r.run(deAna.ID).State != tasks.RunQueued {
		t.Fatalf("bea sustituyó una de ana que no podía cancelar: %+v", r.run(deAna.ID))
	}
	otra := r.lanzar(bea, "revisar")
	if got := r.run(deBea.ID); got.State != tasks.RunCanceled || got.Detail == "" {
		t.Fatalf("no sustituyó la suya: %+v", got)
	}
	ultima := r.lanzar(r.ana, "revisar") // ana administra: sustituye todas las que esperan
	for _, id := range []store.TaskRun{deAna, otra} {
		if r.run(id.ID).State != tasks.RunCanceled {
			t.Fatalf("seguía esperando: %+v", r.run(id.ID))
		}
	}
	if r.run(holder.ID).State != tasks.RunQueued || r.run(ultima.ID).State != tasks.RunQueued || len(r.jig.submits) != 1 {
		t.Fatalf("la que tiene el turno no se toca: %v", r.jig.submits)
	}
	if n := r.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'task.run.canceled'`); n != 3 {
		t.Fatalf("auditoría de las sustituidas: %d", n)
	}
}
