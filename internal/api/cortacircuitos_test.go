package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
)

// Un agente frenado por reversiones no recibe tareas ni se vuelve a habilitar, ni con los permisos de quien mantiene.
func TestQueueBreakerIsLiftedOnlyByAPerson(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.ana, "maintainer")
	f.projectRole(t, f.priv, f.bot, "maintainer")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/queue/breaker", bot, `{"reverts":50,"hours":1}`); code != 403 {
		t.Fatalf("un agente no lo pone: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/queue/breaker", ana, `{"reverts":3,"hours":8}`); code != 204 {
		t.Fatalf("ponerlo: %d %v", code, obj)
	}
	if _, err := f.pool.Exec(context.Background(), `INSERT INTO queue_breaker_stops (project_id, agent, agent_user, txs, hours, stopped_at)
		VALUES ($1, $2, $3, '{1,2,3}', 8, now())`, f.priv.ID, f.bot.Handle, f.bot.ID); err != nil {
		t.Fatal(err)
	}
	code, obj, _ := f.send("POST", priv+"/queue/next", bot, "")
	problem, _ := obj["error"].(map[string]any)
	if code != 403 || problem["code"] != "reverted_too_often" {
		t.Fatalf("frenado: %d %v", code, obj)
	}
	// Su informe lo dice arriba a quien, como miembro, ya puede ver el freno.
	code, obj, _ = f.send("GET", "/api/v1/agents/"+f.bot.Handle+"/report", ana, "")
	if cuts, _ := obj["queue_stops"].([]any); code != 200 || len(cuts) != 1 {
		t.Fatalf("informe: %d %v", code, obj)
	}
	body := `{"agent":"` + f.bot.Handle + `"}`
	if code, obj, _ := f.send("POST", priv+"/queue/breaker/resume", bot, body); code != 403 {
		t.Fatalf("un agente no se habilita: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv+"/queue/breaker", ana, "")
	if stopped, _ := obj["stopped"].([]any); code != 200 || obj["reverts"] != float64(3) || len(stopped) != 1 {
		t.Fatalf("ver: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/breaker/resume", ana, body); code != 200 || obj["resumed"] != true {
		t.Fatalf("habilitar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(1) {
		t.Fatalf("tomar ya habilitado: %d %v", code, obj)
	}
}
