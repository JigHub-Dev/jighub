package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Pausar un plan para solo lo suyo: el resto de la cola se reparte, quien ya tiene una tarea del plan se entera al renovar y al
// reanudar vuelve a salir.
func TestPausePlanHoldsOnlyItsTasks(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	// #1 es el plan con #2 y #3; #4 va por libre.
	if code, obj, _ := f.send("POST", priv+"/issues/plan", ana,
		`{"title":"Plan","tasks":[{"id":"a","title":"Una","queue":true},{"id":"b","title":"Otra","queue":true}]}`); code != 201 {
		t.Fatalf("plan: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Suelta"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/4/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(2) {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/pause", bot, `{"plan":1}`); code != 403 {
		t.Fatalf("pausar como agente: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/pause", ana, `{"plan":1,"reason":"cambia el encargo"}`); code != 204 {
		t.Fatalf("pausar: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", priv+"/issues/2/queue/renew", bot, "")
	if code != 200 || obj["plan_paused"] != float64(1) || obj["queue_paused"] == true {
		t.Fatalf("renovar: %d %v", code, obj)
	}
	// La siguiente es la suelta, no la #3 del plan.
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(4) {
		t.Fatalf("tomar con el plan en pausa: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", priv+"/queue/next", bot, "")
	if code != 200 || obj["taken"] != false {
		t.Fatalf("no queda nada fuera del plan: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv+"/issues/1/plan", ana, "")
	if paused, _ := obj["paused"].(map[string]any); code != 200 || paused["number"] != float64(1) || paused["by"] != f.ana.Handle {
		t.Fatalf("avance: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv+"/queue/limits", ana, "")
	if plans, _ := obj["paused_plans"].([]any); code != 200 || len(plans) != 1 {
		t.Fatalf("límites: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", priv+"/queue/pause?plan=3", ana, ""); code != 409 {
		t.Fatalf("reanudar una tarea parada desde arriba: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", priv+"/queue/pause?plan=1", ana, ""); code != 204 {
		t.Fatalf("reanudar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(3) {
		t.Fatalf("tomar al reanudar: %d %v", code, obj)
	}
}
