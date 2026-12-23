package web_test

import (
	"net/url"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/tasks"
)

// Cada proyecto guarda lo que eligió quien administra, y por omisión 90 y 14 días.
func TestTareasRetencion(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	run := r.lanzar(r.ana, "revisar")
	r.acaba(run, 0)
	const page = "/equipo/jig/tareas/secretos"
	expect(t, r.get(t, page), 200, "Cuánto se guarda", `value="90"`, `value="14"`)
	clean := func() int {
		t.Helper()
		if err := r.srv.TaskRuns().Clean(r.ctx); err != nil {
			t.Fatal(err)
		}
		return taskRows(t, r.env, "true")
	}
	r.sql(t, `UPDATE task_runs SET created_at = now() - interval '40 days'`)
	if n := clean(); n != 1 {
		t.Fatalf("se borró antes de tiempo: %d", n)
	}
	for _, bad := range []url.Values{{"ejecuciones": {"366"}, "archivos": {"14"}}, {"ejecuciones": {"30"}, "archivos": {"31"}},
		{"ejecuciones": {"0"}, "archivos": {"0"}}, {"ejecuciones": {"x"}, "archivos": {"1"}}} {
		expect(t, r.postForm(t, "/equipo/jig/tareas/retencion", bad), 303)
	}
	if n := r.cuenta(t, `SELECT count(*) FROM task_retention`); n != 0 {
		t.Fatalf("se guardó lo que no vale: %d", n)
	}
	expect(t, r.postForm(t, "/equipo/jig/tareas/retencion", url.Values{"ejecuciones": {"30"}, "archivos": {"7"}}), 303)
	expect(t, r.get(t, page), 200, `value="30"`, `value="7"`)
	if n := r.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'task.retention.set'`); n != 1 {
		t.Fatalf("auditoría: %d", n)
	}
	if n := clean(); n != 0 {
		t.Fatalf("no se borró lo vencido: %d", n)
	}
}

// Solo una persona que administra: ni quien puede entrar cambios ni un token.
func TestTareasRetencionSoloQuienAdministra(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true"})
	bea := r.colaboradora()
	err := r.srv.TaskRuns().Secrets.SetRetention(r.ctx, authz.ActorOf(bea), r.proj, tasks.Retention{RunDays: 1, FileDays: 1}, "203.0.113.1")
	if err == nil {
		t.Fatal("quien no administra cambió los plazos")
	}
	r.sessionFor(t, bea.ID)
	expect(t, r.postForm(t, "/equipo/jig/tareas/retencion", url.Values{"ejecuciones": {"1"}, "archivos": {"1"}}), 403)
	if n := r.cuenta(t, `SELECT count(*) FROM task_retention`); n != 0 {
		t.Fatalf("se guardó: %d", n)
	}
}
