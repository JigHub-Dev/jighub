package api_test

import (
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/deps"
)

// El SBOM de un @N o de una versión lee archivos: pide token aunque el proyecto sea público, y en uno privado quien no lo lee no
// sabe ni que existe.
func TestSBOMAUnCambioPideToken(t *testing.T) {
	f := setup(t)
	f.a.SetTools(api.Tools{Deps: &deps.Service{Q: f.q, Pool: f.pool, Authz: authz.New(f.q)}})
	reader := f.token(t, f.ana, f.ana, authz.ProjectRead)
	outsider := f.token(t, f.beto, f.beto, authz.ProjectRead)
	pub, priv := "/api/v1/projects/acme/abierto/dependencies/sbom", "/api/v1/projects/acme/cerrado/dependencies/sbom"
	if code, _, _ := f.send("GET", pub+"?change=1", "", ""); code != 401 {
		t.Fatalf("anónimo: %d", code)
	}
	if code, obj, _ := f.send("GET", pub+"?change=1&release=v1", reader, ""); code != 400 || errCode(obj) != "invalid_request" {
		t.Fatalf("los dos a la vez: %d %v", code, obj)
	}
	if code, obj, _ := f.send("GET", pub+"?change=1&format=otro", reader, ""); code != 400 {
		t.Fatalf("formato: %d %v", code, obj)
	}
	if code, _, _ := f.send("GET", priv+"?change=1", outsider, ""); code != 404 {
		t.Fatalf("sin lectura: %d", code)
	}
}
