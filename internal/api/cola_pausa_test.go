package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Con el reparto pausado nadie toma, quien ya tiene algo lo renueva y lo suelta, y al reanudar se vuelve a repartir.
func TestQueuePauseLetsTheHeldWorkFinish(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	for n, path := range []string{priv + "/issues/1/queue", priv + "/issues/2/queue"} {
		if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
			t.Fatalf("crear %d: %d %v", n, code, obj)
		}
		if code, obj, _ := f.send("PUT", path, ana, `{}`); code != 204 {
			t.Fatalf("poner %d: %d %v", n, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(1) {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	// Un agente no pausa ni reanuda.
	for _, method := range []string{"POST", "DELETE"} {
		if code, obj, _ := f.send(method, priv+"/queue/pause", bot, ""); code != 403 {
			t.Fatalf("%s como agente: %d %v", method, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", priv+"/queue/pause", ana, `{"reason":"voy a reescribir los encargos"}`); code != 204 {
		t.Fatalf("pausar: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", priv+"/queue/next", bot, "")
	why, _ := obj["paused"].(string)
	if code != 200 || obj["taken"] != false || !strings.Contains(why, "voy a reescribir los encargos") {
		t.Fatalf("tomar en pausa: %d %v", code, obj)
	}
	code, obj, _ = f.send("POST", "/api/v1/user/queue/next", bot, "")
	if code != 200 || obj["taken"] != false {
		t.Fatalf("tomar de todas en pausa: %d %v", code, obj)
	}
	if skipped, _ := obj["skipped"].([]any); len(skipped) != 1 {
		t.Fatalf("tomar de todas no dice que está pausado: %v", obj)
	}
	code, obj, _ = f.send("POST", priv+"/issues/1/queue/renew", bot, "")
	if code != 200 || obj["queue_paused"] != true {
		t.Fatalf("renovar en pausa: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv+"/queue/limits", ana, "")
	paused, _ := obj["paused"].(map[string]any)
	if code != 200 || paused["by"] != f.ana.Handle || obj["lease_hours"] != float64(2) {
		t.Fatalf("límites en pausa: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", bot, `{"reason":"paran","tried":"medio"}`); code != 204 {
		t.Fatalf("soltar en pausa: %d %v", code, obj)
	}
	if code, obj, _ := f.send("DELETE", priv+"/queue/pause", ana, ""); code != 204 {
		t.Fatalf("reanudar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(2) {
		t.Fatalf("tomar al reanudar: %d %v", code, obj)
	}
}
