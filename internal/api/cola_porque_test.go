package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// La cola dice por tarea por qué no se la lleva nadie: el agente se ve a sí mismo; otro miembro, sin nombres.
func TestQueueSaysWhyNobodyTakesIt(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	f.projectRole(t, f.priv, f.beto, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"level":"alto"}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	reasons := func(token string) string {
		t.Helper()
		code, obj, list := f.send("GET", priv+"/queue", token, "")
		if code != 200 || len(list) != 1 {
			t.Fatalf("cola: %d %v %v", code, obj, list)
		}
		all, _ := list[0].(map[string]any)["reasons"].([]any)
		var out []string
		for _, x := range all {
			out = append(out, x.(string))
		}
		return strings.Join(out, "\n")
	}
	if got := reasons(bot); !strings.Contains(got, "Ningún agente ha pedido") {
		t.Fatalf("sin quien pida: %q", got)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"level":"bajo"}`); code != 200 || obj["taken"] != false {
		t.Fatalf("no encaja: %d %v", code, obj)
	}
	if got := reasons(bot); !strings.Contains(got, "@claude-ana: el nivel") {
		t.Fatalf("el propio: %q", got)
	}
	got := reasons(beto)
	if !strings.Contains(got, "Un agente de otra persona: el nivel") || strings.Contains(got, "claude-ana") {
		t.Fatalf("ajeno: %q", got)
	}
}
