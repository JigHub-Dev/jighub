package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Las agotadas se ven con lo que se intentó y las devuelve, por número, una persona.
func TestQueueExhaustedAndRetry(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	// Tres agentes lo prueban y lo sueltan.
	for _, name := range []string{"uno", "dos", "tres"} {
		if code, obj, _ := f.send("POST", priv+"/queue/next", ana, `{"agent":"`+name+`"}`); code != 200 || obj["number"] != float64(1) {
			t.Fatalf("tomar %s: %d %v", name, code, obj)
		}
		if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", ana, `{"agent":"`+name+`","reason":"no sale","tried":"reiniciar"}`); code != 204 {
			t.Fatalf("soltar %s: %d %v", name, code, obj)
		}
	}
	code, obj, _ := f.send("GET", priv+"/queue/exhausted", ana, "")
	data, _ := obj["data"].([]any)
	if code != 200 || len(data) != 1 {
		t.Fatalf("agotadas: %d %v", code, obj)
	}
	first, _ := data[0].(map[string]any)
	if history, _ := first["history"].([]any); first["number"] != float64(1) || len(history) != 3 {
		t.Fatalf("historia: %v", first)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/retry", bot, `{"numbers":[1]}`); code != 403 {
		t.Fatalf("un agente no devuelve: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/retry", ana, `{"numbers":[]}`); code != 422 {
		t.Fatalf("sin números: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", priv+"/queue/retry", ana, `{"numbers":[1]}`)
	if done, _ := obj["done"].([]any); code != 200 || len(done) != 1 {
		t.Fatalf("devolver: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv+"/queue/exhausted", ana, "")
	if data, _ := obj["data"].([]any); code != 200 || len(data) != 0 {
		t.Fatalf("siguen agotadas: %d %v", code, obj)
	}
}
