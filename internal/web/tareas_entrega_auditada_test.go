package web_test

import (
	"context"
	"net/url"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/tasks"
)

// La línea «secretos entregados» de la auditoría existe solo si la entrega quedó guardada.
func TestTareasEntregaFallidaNoConstaComoEntregada(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "secrets": []any{"TOKEN"}})
	expect(t, r.postForm(t, "/equipo/jig/tareas/secretos", url.Values{"nombre": {"TOKEN"}, "secreto": {"valor-de-prueba"}}), 303)
	r.aceptar()
	var runner uuid.UUID
	if err := r.pl.QueryRow(r.ctx, `INSERT INTO runners (org_id, owner_user_id, name, jkt, public_jwk) VALUES ($1, $2, 'r', 'jkt', '{}') RETURNING id`,
		r.proj.OrgID, r.ana.ID).Scan(&runner); err != nil {
		t.Fatal(err)
	}
	r.sql(t, `INSERT INTO runner_projects (org_id, project_id, runner_id) VALUES ($1, $2, $3)`, r.proj.OrgID, r.proj.ID, runner)
	r.sql(t, `INSERT INTO task_secret_runners (org_id, project_id, runner_id) VALUES ($1, $2, $3)`, r.proj.OrgID, r.proj.ID, runner)
	run, err := r.ejecutar(r.ana, 3)
	if err != nil {
		t.Fatal(err)
	}
	// La entrega no se puede guardar (como cuando la ejecución ya acabó).
	r.sql(t, `CREATE FUNCTION no_se_guarda() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no se guarda'; END $$`)
	r.sql(t, `CREATE TRIGGER no_se_guarda BEFORE UPDATE ON task_runs FOR EACH ROW WHEN (NEW.delivered IS NOT NULL) EXECUTE FUNCTION no_se_guarda()`)
	env, err := r.srv.TaskRuns().TakeSecrets(r.ctx, tasks.Box{Project: r.proj, Run: r.run(run.ID), Runner: store.Runner{ID: runner}}, "127.0.0.1")
	if err == nil || len(env) != 0 {
		t.Fatalf("no debía entregarse: %d valores, %v", len(env), err)
	}
	var n int
	if err := r.pl.QueryRow(context.Background(), `SELECT count(*) FROM audit_events WHERE action = 'task.secrets.delivered'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("consta como entregado lo que no se entregó: %d %v", n, err)
	}
}
