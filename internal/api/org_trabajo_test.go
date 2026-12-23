package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// El trabajo en la organización junta lo tomado y lo parado de sus proyectos, con su causa, y solo a quien es miembro.
func TestOrgWorkSaysWhoDoesWhatAndWhatIsStopped(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "contributor")
	ana := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)

	const priv = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := f.send("POST", priv+"/issues/plan", ana,
		`{"title":"Plan","tasks":[{"id":"a","title":"Primera","queue":true},{"id":"b","title":"Segunda","queue":true,"blocked_by":["a"]}]}`); code != 201 {
		t.Fatalf("plan: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", priv+"/queue/next", bot, ""); code != 200 || obj["number"] != float64(2) {
		t.Fatalf("tomar: %d %v", code, obj)
	}

	code, obj, _ := f.send("GET", "/api/v1/orgs/acme/swarm/work", ana, "")
	if code != 200 {
		t.Fatalf("enjambre: %d %v", code, obj)
	}
	agents, _ := obj["agents"].([]any)
	stopped, _ := obj["stopped"].([]any)
	causes, _ := obj["causes"].([]any)
	if len(agents) == 0 || len(stopped) != 1 || len(causes) != 1 {
		t.Fatalf("enjambre: %v", obj)
	}
	first, _ := stopped[0].(map[string]any)
	if first["number"] != float64(3) || first["cause"] != "blocked" || first["project"] != "cerrado" {
		t.Fatalf("parado: %v", first)
	}
	if code, _, _ := f.send("GET", "/api/v1/orgs/no-existe/swarm/work", ana, ""); code != 404 {
		t.Fatalf("organización que no existe: %d", code)
	}
}
