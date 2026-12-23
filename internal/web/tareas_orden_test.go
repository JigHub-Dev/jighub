package web_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/tasks"
)

func publicarTrasRevisar(t *testing.T) *revision {
	t.Helper()
	r := newRevision(t, map[string]any{"run": "true"})
	r.con(func() { r.jig.otras["publicar"] = map[string]any{"run": "true", "needs": []any{"revisar"}} })
	return r
}

// A mano no se deja esperando algo que nadie lanzó; con lo pedido en marcha espera, y sale en cuanto termina bien.
func TestTareasOrdenEsperaYSale(t *testing.T) {
	r := publicarTrasRevisar(t)
	req := tasks.Request{Project: r.proj, Actor: authz.ActorOf(r.ana), Name: "ana", Task: "publicar", Tx: 3}
	if _, err := r.srv.TaskRuns().Run(r.ctx, req); err == nil || !strings.Contains(err.Error(), "revisar") {
		t.Fatalf("se admitió sin lo que pide: %v", err)
	}
	first := r.lanzar(r.ana, "revisar")
	second := r.lanzar(r.ana, "publicar")
	if second.JobID != "" || len(r.jig.submits) != 1 {
		t.Fatalf("no esperó: %+v %v", second, r.jig.submits)
	}
	expect(t, r.get(t, "/equipo/jig/tareas/ejecuciones/"+second.ID.String()), 200, "Espera que salga bien en @3")
	r.tick()
	if len(r.jig.submits) != 1 {
		t.Fatalf("el reloj se saltó el orden: %v", r.jig.submits)
	}
	r.acaba(first, 0)
	if got := r.run(second.ID); got.JobID == "" {
		t.Fatalf("no salió al terminar lo que pedía: %+v", got)
	}
}

// Si lo pedido falla, la que esperaba se cancela con el motivo.
func TestTareasOrdenFallaLoPedido(t *testing.T) {
	r := publicarTrasRevisar(t)
	first := r.lanzar(r.ana, "revisar")
	second := r.lanzar(r.ana, "publicar")
	r.acaba(first, 1)
	got := r.run(second.ID)
	if got.State != tasks.RunCanceled || !strings.Contains(got.Detail, "«revisar» no salió bien en @3") || len(r.jig.submits) != 1 {
		t.Fatalf("siguió esperando: %+v", got)
	}
}

// Por `land` no se crea nada hasta que lo pedido salió bien, y sale sobre el @N en que salió aunque la punta haya avanzado.
func TestTareasOrdenAutomatica(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	r.con(func() {
		r.jig.otras["publicar"] = map[string]any{"run": "true", "needs": []any{"revisar"}, "on": []any{"land"}}
	})
	// `aceptar` acepta la primera huella que ofrece la pantalla: aquí hace falta la de `publicar`.
	defs, err := tasks.Load(r.ctx, r.srv.TaskRuns().Jig, r.proj.JigdProject, 0)
	if err != nil {
		t.Fatal(err)
	}
	d, _ := defs.Find("publicar")
	if err := r.srv.TaskRuns().Secrets.Accept(r.ctx, authz.ActorOf(r.ana), r.proj, d, defs.Tx, d.Fingerprint(), "203.0.113.1"); err != nil {
		t.Fatal(err)
	}
	r.trigger()
	if n := taskRows(t, r.env, "task = 'publicar'"); n != 0 {
		t.Fatalf("se creó antes de tiempo: %d", n)
	}
	first := r.lanzar(r.ana, "revisar")
	// Sale en cuanto se sabe que terminó bien lo que pide, sin esperar a la vuelta del reloj: aquí solo se pregunta por ella.
	r.con(func() { r.jig.salidas[first.JobID] = 0 })
	r.sql(r.t, `UPDATE task_runs SET checked_at = NULL`)
	if _, err := r.srv.TaskRuns().Refresh(authz.AsSystem(r.ctx), r.proj, first, 0); err != nil {
		t.Fatal(err)
	}
	if n := taskRows(t, r.env, "task = 'publicar' AND tx = 3"); n != 1 {
		t.Fatalf("esperó al reloj: %d", n)
	}
	r.con(func() { r.jig.tip = 4 })
	r.trigger()
	if n := taskRows(t, r.env, "task = 'publicar' AND tx = 3 AND job_id <> ''"); n != 1 {
		t.Fatalf("no salió sobre @3: %d", n)
	}
	r.trigger()
	if n := taskRows(t, r.env, "task = 'publicar'"); n != 1 {
		t.Fatalf("se repitió: %d", n)
	}
}
