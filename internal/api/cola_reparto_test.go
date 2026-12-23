package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Talla, nivel y carpetas por la API: quien pone es una persona que ordena la cola; lo que declara el agente solo reparte.
func TestQueueFitBySizeAndLevel(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	beto := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"size":"enorme"}`); code != 422 {
		t.Fatalf("talla rara: %d %v", code, obj)
	}
	// Ni el agente ni quien no tiene acceso ponen talla o nivel.
	if code, _, _ := f.send("PUT", priv+"/issues/1/queue", bot, `{"level":"bajo"}`); code != 403 {
		t.Fatalf("un agente no pone nivel: %d", code)
	}
	if code, _, _ := f.send("PUT", priv+"/issues/1/queue", beto, `{"level":"bajo"}`); code != 404 {
		t.Fatalf("sin acceso: %d", code)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"size":"grande","level":"alto","folders":["docs"]}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	for _, in := range []string{`{}`, `{"level":"medio"}`, `{"level":"alto","max_size":"mediana"}`, `{"level":"alto","folders":["motor"]}`} {
		if code, obj, _ := f.send("POST", priv+"/queue/next", bot, in); code != 200 || obj["taken"] != false {
			t.Fatalf("%s no encaja: %d %v", in, code, obj)
		}
	}
	code, obj, _ := f.send("POST", priv+"/queue/next", bot, `{"level":"alto","folders":["docs"]}`)
	if code != 200 || obj["taken"] != true || obj["size"] != "grande" || obj["level"] != "alto" {
		t.Fatalf("tomar: %d %v", code, obj)
	}
}
