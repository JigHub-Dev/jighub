package api_test

import (
	"encoding/json"
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Pedir un hito o una etiqueta que no está dice cuáles hay, y no abre nada.
func TestErroresDicenLosValoresAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)

	if code, obj, _ := f.send("POST", base+"/milestones", maint, `{"title":"v1"}`); code != 201 {
		t.Fatalf("hito: %d %v", code, obj)
	}
	for cuerpo, quiere := range map[string]string{
		`{"title":"x","milestone":"v9"}`:       "Hay: «v1»",
		`{"title":"x","labels":["no-existe"]}`: "no-existe",
		`{"title":"x","assignees":["nadie"]}`:  "list_assignees",
	} {
		code, obj, _ := f.send("POST", base+"/issues", maint, cuerpo)
		dicho, _ := json.Marshal(obj)
		if code != 422 || !strings.Contains(string(dicho), quiere) {
			t.Errorf("%s: %d %s, quería %q", cuerpo, code, dicho, quiere)
		}
	}
}
