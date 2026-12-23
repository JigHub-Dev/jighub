package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// Quien repartió un issue ve al retomar en qué van sus tareas.
func TestResumePlans(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.projectRole(t, f.priv, f.bot, "maintainer")
	bot := f.token(t, f.bot, f.ana, authz.UserRead, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	const priv = "/api/v1/projects/acme/cerrado"
	plan := `{"title":"Plan","tasks":[{"id":"a","title":"Una"},{"id":"b","title":"Otra","blocked_by":["a"]}]}`
	if code, obj, _ := f.send("POST", priv+"/issues/plan", bot, plan); code != 201 {
		t.Fatalf("plan: %d %v", code, obj)
	}
	code, obj, _ := f.send("GET", "/api/v1/user/resume", bot, "")
	plans, _ := obj["plans"].([]any)
	if code != 200 || len(plans) != 1 {
		t.Fatalf("retomar: %d %v", code, obj)
	}
	first, _ := plans[0].(map[string]any)
	if first["number"] != float64(1) || first["total"] != float64(2) || first["pending"] != float64(1) || first["blocked"] != float64(1) {
		t.Fatalf("plan: %v", first)
	}
}
