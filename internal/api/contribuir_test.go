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
