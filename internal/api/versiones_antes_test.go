package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// La lista de antes de publicar mira el verde y el hito que se llama como la etiqueta, y publicar puede cerrarlo.
func TestAntesDePublicarYCerrarElHito(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withReleases(t)
	const base = "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)

	if code, o, _ := f.send("POST", base+"/milestones", maint, `{"title":"0.1"}`); code != 201 {
		t.Fatalf("hito: %d %v", code, o)
	}
	if code, o, _ := f.send("POST", base+"/releases", maint, `{"tag":"v0.1","tx":4,"notes":"n"}`); code != 201 {
		t.Fatalf("borrador: %d %v", code, o)
	}
	if code, o, _ := f.send("GET", base+"/releases/v0.1/readiness", reader, ""); code != 403 {
		t.Fatalf("sin project.land: %d %v", code, o)
	}
	code, o, _ := f.send("GET", base+"/releases/v0.1/readiness", maint, "")
	if code != 200 {
		t.Fatalf("lista: %d %v", code, o)
	}
	states := map[string]string{}
	for _, c := range o["checks"].([]any) {
		m := c.(map[string]any)
		states[m["code"].(string)] = m["state"].(string)
	}
	if states["green"] != "ok" || states["milestone"] != "ok" || len(states) != 2 {
		t.Fatalf("puntos: %v", o["checks"])
	}
	code, o, _ = f.send("POST", base+"/releases/v0.1/publish?close_milestone=true", maint, "")
	if code != 200 || o["milestone_closed"] != "0.1" {
		t.Fatalf("publicar: %d %v", code, o)
	}
	code, o, _ = f.send("GET", base+"/releases/v0.1/readiness", maint, "")
	if code != 200 || len(o["checks"].([]any)) != 0 {
		t.Fatalf("publicada y con el hito cerrado: %d %v", code, o)
	}
	if ms, _ := o["milestone"].(map[string]any); ms == nil || !strings.EqualFold(ms["state"].(string), "closed") {
		t.Fatalf("hito: %v", o["milestone"])
	}
}
