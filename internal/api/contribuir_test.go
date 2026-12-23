package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
)

func TestAPIComoContribuir(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/contributing", "", "")
	if code != http.StatusOK || obj["proposals_who"] == "" {
		t.Fatalf("un proyecto público lo dice sin cuenta: %d %v", code, obj)
	}
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, obj, _ = f.send("GET", "/api/v1/projects/acme/cerrado/contributing", outsider, ""); code != http.StatusNotFound {
		t.Fatalf("de un privado no dice nada a quien no lo lee: %d %v", code, obj)
	}
}

func TestAPIContribuirDiceLaParticipacion(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	part := func(token string) map[string]any {
		code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/contributing", token, "")
		if code != http.StatusOK {
			t.Fatalf("contributing: %d %v", code, obj)
		}
		p, _ := obj["participation"].(map[string]any)
		return p
	}
	if p := part(""); p == nil || p["you"] != nil || p["comments_from_outside"] != true {
		t.Errorf("sin cuenta no hay «you»: %v", p)
	}
	if p := part(f.token(t, f.beto, f.beto, authz.ProjectRead)); p == nil || p["you"] == nil {
		t.Errorf("con token se dice qué puedes: %v", p)
	}
}
