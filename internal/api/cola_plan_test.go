package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Con `under`, un agente solo recibe lo que cuelga de ese issue, aunque antes en la cola haya otra cosa.
func TestQueueTakeUnderPlan(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Suelta"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"priority":"alta"}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/plan", ana, `{"title":"Plan","tasks":[{"id":"a","title":"Parte","queue":true}]}`); code != 201 {
		t.Fatalf("plan: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"under":2}`)
	if code != 200 || obj["taken"] != true || obj["number"] != float64(3) {
		t.Fatalf("del plan: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", priv+"/queue/next", bot, `{"under":2}`)
	if code != 200 || obj["taken"] != false {
		t.Fatalf("no queda nada del plan: %d %v", code, obj)
	}
	// Dice por qué: lo único del plan en la cola ya lo tiene un agente.
	idle, _ := obj["idle"].([]any)
	if len(idle) != 1 {
		t.Fatalf("motivos: %v", obj["idle"])
	}
	if first, _ := idle[0].(map[string]any); first["count"] != float64(1) || first["reason"] != "ya los tiene un agente" {
		t.Fatalf("motivo: %v", first)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"under":99}`); code != 404 {
		t.Fatalf("plan que no existe: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", "/api/v1/user/queue/next", bot, `{"under":2}`); code != 422 {
		t.Fatalf("sin proyecto: %d %v", code, obj)
	}
}
