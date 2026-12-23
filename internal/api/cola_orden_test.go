package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Ordenar varios cambia en qué orden se reparten; un agente no puede y lo que no está en la cola se dice.
func TestQueueOrderInBulk(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	for _, n := range []string{"1", "2", "3"} {
		if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
			t.Fatalf("crear %s: %d %v", n, code, obj)
		}
		if code, obj, _ := f.send("PUT", priv+"/issues/"+n+"/queue", ana, `{}`); code != 204 {
			t.Fatalf("poner %s: %d %v", n, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", priv+"/queue/order", bot, `{"numbers":[3]}`); code != 403 {
		t.Fatalf("como agente: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/order", ana, `{}`); code != 422 {
		t.Fatalf("sin nada: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", priv+"/queue/order", ana, `{"numbers":[3,2,9]}`)
	if missing, _ := obj["not_queued"].([]any); code != 200 || len(missing) != 1 || missing[0] != float64(9) {
		t.Fatalf("ordenar: %d %v", code, obj)
	}
	for _, want := range []float64{3, 2, 1} {
		if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != want {
			t.Fatalf("tomar: %d %v, quería %v", code, obj, want)
		}
	}
}
