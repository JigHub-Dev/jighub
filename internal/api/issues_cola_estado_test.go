package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// El detalle de un issue dice cómo está en la cola, y solo a los miembros del proyecto.
func TestIssueShowsQueueState(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues", ana, `{"title":"Tarea"}`); code != 201 {
		t.Fatalf("crear: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", priv+"/issues/1", ana, "")
	if _, found := obj["queue"]; code != 200 || found {
		t.Fatalf("fuera de la cola no se dice nada: %d %v", code, obj["queue"])
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/1/queue", ana, `{"priority":"alta"}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv+"/issues/1", ana, "")
	q, _ := obj["queue"].(map[string]any)
	if code != 200 || q["priority"] != "alta" || q["agent"] != nil {
		t.Fatalf("libre en la cola: %d %v", code, q)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["taken"] != true {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/issues/1/queue/renew", bot, `{"done":"la mitad","remaining":"las pruebas"}`); code != 200 && code != 204 {
		t.Fatalf("renovar: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", priv+"/issues/1", ana, "")
	q, _ = obj["queue"].(map[string]any)
	saved, _ := q["saved"].(map[string]any)
	if code != 200 || q["agent"] == nil || q["expires_at"] == nil || saved["remaining"] != "las pruebas" {
		t.Fatalf("tomado: %d %v", code, q)
	}

	// Un proyecto público: quien no es miembro lee el issue, no quién lo tiene.
	const pub = "/api/v1/projects/acme/abierto"
	f.projectRole(t, f.pub, f.ana, "maintainer")
	if code, obj, _ := f.send("POST", pub+"/issues", ana, `{"title":"Pública"}`); code != 201 {
		t.Fatalf("crear público: %d %v", code, obj)
	}
	if code, obj, _ := f.send("PUT", pub+"/issues/1/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner público: %d %v", code, obj)
	}
	eva, err := f.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", f.token(t, eva, eva, authz.ProjectRead)} {
		code, obj, _ = f.send("GET", pub+"/issues/1", token, "")
		if _, found := obj["queue"]; code != 200 || found {
			t.Fatalf("quien no es miembro no ve la cola: %d %v", code, obj["queue"])
		}
	}
}
