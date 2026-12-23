package web_test

import "testing"

// Con el entorno bloqueado, una tarea que despliega ahí no sale ni sola ni a mano; la que esperaba se cancela.
func TestTareasEntornoBloqueado(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "environment": "produccion", "on": []any{"land"}})
	r.aceptar()
	esperaba := r.lanzar(r.ana, "revisar")
	r.sql(t, `INSERT INTO environments (project_id, name, locked_at, lock_reason) VALUES ($1, 'produccion', now(), 'mirando una caída')`, r.proj.ID)
	r.tick()
	if got := r.run(esperaba.ID); got.State != "canceled" {
		t.Fatalf("la que esperaba: %s %q", got.State, got.Detail)
	}
	if _, err := r.ejecutar(r.ana, 3); err == nil {
		t.Fatal("se lanzó con el entorno bloqueado")
	}
	r.con(func() { r.jig.tip = 4 })
	r.trigger()
	if n := taskRows(t, r.env, "trigger_kind = 'land'"); n != 0 {
		t.Fatalf("salió sola con el entorno bloqueado: %d", n)
	}
	r.sql(t, `UPDATE environments SET locked_at = NULL, lock_reason = '' WHERE project_id = $1`, r.proj.ID)
	r.trigger()
	if n := taskRows(t, r.env, "trigger_kind = 'land' AND tx = 4"); n != 1 {
		t.Fatalf("al desbloquear no salió sobre lo último: %d", n)
	}
}

// Donde solo despliegan las personas elegidas, quien no lo es no despliega lanzando una tarea.
func TestTareasEntornoSoloElegidas(t *testing.T) {
	r := newRevision(t, map[string]any{"run": "true", "environment": "produccion"})
	bea := r.colaboradora()
	r.sql(t, `INSERT INTO environments (project_id, name, people_only) VALUES ($1, 'produccion', true)`, r.proj.ID)
	if _, err := r.ejecutar(bea, 3); err == nil || taskRows(t, r.env, "true") != 0 {
		t.Fatalf("bea desplegó sin estar elegida: %v", err)
	}
	r.sql(t, `INSERT INTO environment_deployers (environment_id, project_id, user_id) SELECT id, project_id, $2 FROM environments WHERE project_id = $1`, r.proj.ID, bea.ID)
	if _, err := r.ejecutar(bea, 3); err != nil {
		t.Fatal(err)
	}
}
