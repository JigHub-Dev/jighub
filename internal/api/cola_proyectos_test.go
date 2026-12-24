package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// La cola de todos los proyectos sale de uno en uno, por prioridad, y solo de donde quien llama podría tomar pidiéndolo allí.
func TestQueueAcrossProjectsSaysWhy(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	const priv, next = "/api/v1/projects/acme/cerrado", "/api/v1/user/queue/next"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"priority":"normal"}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", next, bot, ""); code != 200 || obj["taken"] != true {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	// Mientras la tiene no hay nada libre que explicar.
	if code, obj, _ := f.send("POST", next, bot, ""); code != 200 || obj["taken"] != false || obj["skipped"] != nil {
		t.Fatalf("con ella tomada: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/release", bot, `{"reason":"no sale","tried":"mirarlo"}`); code != 204 {
		t.Fatalf("soltar: %d %v", code, obj)
	}
	code, obj, _ := f.send("POST", next, bot, "")
	skipped, _ := obj["skipped"].([]any)
	if code != 200 || obj["taken"] != false || len(skipped) != 1 {
		t.Fatalf("soltada: %d %v", code, obj)
	}
	why := skipped[0].(map[string]any)
	if why["project"] != "cerrado" || why["code"] != "not_for_you" || why["reason"] != "1 los soltaste tú (#1)" {
		t.Errorf("motivo: %v", why)
	}
}

func TestQueueAcrossProjects(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	f.projectRole(t, f.pub, f.bot, "contributor")
	writer := []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectLand}
	ana := f.token(t, f.ana, f.ana, writer...)
	beto := f.token(t, f.beto, f.beto, writer...)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)

	const priv, pub, next, mine = "/api/v1/projects/acme/cerrado", "/api/v1/projects/acme/abierto", "/api/v1/user/queue/next", "/api/v1/user/queue"
	for base, priority := range map[string]string{priv: "normal", pub: "alta"} {
		if code, obj, _ := f.send("POST", base+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
		if code, obj, _ := f.send("PUT", base+"/issues/1/queue", ana, `{"priority":"`+priority+`"}`); code != 204 {
			t.Fatalf("poner: %d %v", code, obj)
		}
	}
	list := func(tok string) []any {
		t.Helper()
		code, obj, _ := f.send("GET", mine, tok, "")
		if code != 200 {
			t.Fatalf("lista: %d %v", code, obj)
		}
		data, _ := obj["data"].([]any)
		return data
	}
	if got := list(bot); len(got) != 2 || got[0].(map[string]any)["project"] != "abierto" {
		t.Fatalf("la de prioridad alta primero: %v", got)
	}

	// Quien no es miembro de ninguno no ve ni toma nada, ni del público.
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	outsider := f.token(t, eva, eva, authz.ProjectRead, authz.ProjectComment)
	if got := list(outsider); len(got) != 0 {
		t.Errorf("ajena ve %v", got)
	}
	if code, obj, _ := f.send("POST", next, outsider, `{"agent":"de-eva"}`); code != 200 || obj["taken"] != false || obj["skipped"] != nil {
		t.Errorf("ajena toma: %d %v", code, obj)
	}
	for _, x := range list(beto) {
		if x.(map[string]any)["project"] == "cerrado" {
			t.Errorf("sin acceso al privado ve %v", x)
		}
	}
	if code, _, _ := f.send("POST", next, reader, `{"agent":"uno"}`); code != 403 {
		t.Fatalf("token de solo lectura: %d", code)
	}
	if code, _, _ := f.send("POST", next, "", `{"agent":"uno"}`); code != 401 {
		t.Fatalf("sin token: %d", code)
	}

	for _, want := range []string{"abierto", "cerrado"} {
		code, obj, _ := f.send("POST", next, bot, "")
		if code != 200 || obj["taken"] != true || obj["project"] != want || obj["org"] != "acme" || obj["brief"] == "" {
			t.Fatalf("tomar de %s: %d %v", want, code, obj)
		}
	}
	if code, obj, _ := f.send("POST", next, bot, ""); code != 200 || obj["taken"] != false {
		t.Fatalf("ya no queda: %d %v", code, obj)
	}
	if got := list(bot); len(got) != 2 || got[0].(map[string]any)["agent"] != "claude-ana" {
		t.Fatalf("lo tomado sigue en mi cola: %v", got)
	}
}
