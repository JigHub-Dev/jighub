package api_test

import (
	"testing"

	"jighub/internal/authz"
)

// La hoja de ruta por la API: la de un proyecto público sin token, la de uno privado solo a quien lo lee, y la de la
// organización sin nada de lo que quien llama no puede leer.
func TestHojaDeRutaAPI(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withReleases(t)
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	f.maintains(t, f.ana, f.pub)
	for base, title := range map[string]string{"/api/v1/projects/acme/abierto": "publico", "/api/v1/projects/acme/cerrado": "secreto"} {
		if code, obj, _ := f.send("POST", base+"/milestones", maint, `{"title":"`+title+`","due_on":"2099-01-10"}`); code != 201 {
			t.Fatalf("hito: %d %v", code, obj)
		}
	}
	titles := func(o map[string]any) string {
		out := ""
		for _, m := range o["upcoming"].([]any) {
			for _, h := range m.(map[string]any)["milestones"].([]any) {
				out += h.(map[string]any)["title"].(string) + " "
			}
		}
		return out
	}

	code, o, _, _ := f.get("/api/v1/projects/acme/abierto/roadmap", "")
	if code != 200 || titles(o) != "publico " {
		t.Fatalf("pública sin token: %d %v", code, o)
	}
	if code, _, _, _ := f.get("/api/v1/projects/acme/cerrado/roadmap", ""); code != 404 {
		t.Fatalf("privada sin token: %d", code)
	}
	if code, o, _, _ := f.get("/api/v1/orgs/acme/roadmap", ""); code != 200 || titles(o) != "publico " {
		t.Fatalf("organización sin token: %d %v", code, o)
	}
	if code, o, _, _ := f.get("/api/v1/orgs/acme/roadmap", maint); code != 200 || len(titles(o)) != len("publico secreto ") {
		t.Fatalf("organización con token de quien lee los dos: %d %v", code, o)
	}
	if code, _, _, _ := f.get("/api/v1/orgs/nadie/roadmap", ""); code != 404 {
		t.Fatalf("organización que no existe: %d", code)
	}
}
