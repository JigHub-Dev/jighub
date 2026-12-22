package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
)

func TestAPICita(t *testing.T) {
	f := setup(t)
	f.withCommunity()
	if code, obj, _ := f.send("GET", "/api/v1/projects/acme/abierto/citation", "", ""); code != http.StatusNotFound {
		t.Fatalf("sin CITATION.cff: %d %v", code, obj)
	}
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)
	if code, obj, _ := f.send("GET", "/api/v1/projects/acme/cerrado/citation", outsider, ""); code != http.StatusNotFound {
		t.Fatalf("de un privado no dice nada: %d %v", code, obj)
	}
}
