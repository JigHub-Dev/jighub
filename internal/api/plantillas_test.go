package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Abrir un issue con plantilla vale lo que vale el formulario de la web: obligatorios, opciones y casillas.
func TestIssueConPlantillaAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	base := "/api/v1/projects/acme/abierto"
	tok := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	code, obj, _ := f.send("GET", base+"/issue-templates", "", "")
	if code != 200 || obj["blank_enabled"] != true || len(obj["templates"].([]any)) != 3 {
		t.Fatalf("plantillas: %d %v", code, obj)
	}
	if links, ok := obj["contact_links"].([]any); !ok || len(links) != 0 {
		t.Errorf("contact_links: %v", obj["contact_links"])
	}
	for body, want := range map[string]string{
		`{"title":"x","template":"nada"}`:                                                             "unknown_template",
		`{"title":"x","fields":{"que-paso":"a"}}`:                                                     "invalid",
		`{"title":"x","template":"fallo","body":"a"}`:                                                 "invalid",
		`{"title":"x","template":"fallo","fields":{}}`:                                                "invalid_fields",
		`{"title":"x","template":"fallo","fields":{"no":1}}`:                                          "invalid_fields",
		`{"title":"x","template":"fallo","fields":{"que-paso":"a","esperaba":"b","gravedad":"Otra"}}`: "invalid_fields",
	} {
		if code, obj, _ := f.send("POST", base+"/issues", tok, body); code != 422 || errCode(obj) != want {
			t.Errorf("%s: %d %v, quiero %s", body, code, obj, want)
		}
	}
	code, obj, _ = f.send("POST", base+"/issues", tok,
		`{"title":"No sale","template":"fallo","fields":{"que-paso":"a","esperaba":"b","gravedad":"Me bloquea","comprobado":["Busqué un issue igual y no lo encontré"]}}`)
	if code != 201 || obj["kind"] != "issue" {
		t.Fatalf("con plantilla: %d %v", code, obj)
	}
	code, obj, _ = f.send("GET", base+"/issues/1", "", "")
	if body, _ := obj["body"].(string); code != 200 || !strings.Contains(body, "### Qué pasó\n\na") || !strings.Contains(body, "- [x] Busqué") {
		t.Fatalf("descripción compuesta: %d %v", code, obj)
	}
}
