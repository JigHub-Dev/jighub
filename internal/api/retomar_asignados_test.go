package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Lo asignado a mano sale al retomar; lo tomado de la cola no se repite.
func TestResumeAssigned(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.UserRead, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	for _, body := range []string{`{"title":"A mano","assignees":["claude-ana"]}`, `{"title":"De la cola"}`} {
		if code, obj, _ := f.send("POST", priv+"/issues", ana, body); code != 201 {
			t.Fatalf("crear: %d %v", code, obj)
		}
	}
	if code, obj, _ := f.send("PUT", priv+"/issues/2/queue", ana, `{}`); code != 204 {
		t.Fatalf("poner: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["taken"] != true {
		t.Fatalf("tomar: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", "/api/v1/user/resume", bot, "")
	assigned, _ := obj["assigned"].([]any)
	if code != 200 || len(assigned) != 1 {
		t.Fatalf("retomar: %d %v", code, obj)
	}
	if first, _ := assigned[0].(map[string]any); first["project"] != "acme/cerrado" || first["number"] != float64(1) {
		t.Fatalf("asignado: %v", first)
	}
}
