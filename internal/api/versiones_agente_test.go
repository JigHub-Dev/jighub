package api_test

import (
	"net/http"
	"testing"

	"jighub/internal/authz"
)

// Un agente abre la discusión de una versión si él y quien responde por él pueden publicar versiones.
func TestAPIAgenteAbreDiscusionDeVersion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	f.withCommunity()
	f.withReleases(t)
	f.maintains(t, f.ana, f.pub)
	const base = "/api/v1/projects/acme/abierto/releases"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	sinPublicar := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment)
	agent := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)

	if code, obj, _ := f.send("POST", base, maint, `{"tag":"v1","notes":"Notas.","tx":4,"publish":true}`); code != http.StatusCreated {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	if code, obj, _ := f.send("POST", base+"/v1/discussion", sinPublicar, ""); code != http.StatusForbidden {
		t.Fatalf("sin permiso de publicar: %d %v", code, obj)
	}
	// Con el permiso en el token no basta: el agente tiene que poder publicar en el proyecto.
	if code, obj, _ := f.send("POST", base+"/v1/discussion", agent, ""); code != http.StatusForbidden {
		t.Fatalf("sin rol: %d %v", code, obj)
	}
	f.maintains(t, f.bot, f.pub)
	if code, obj, _ := f.send("POST", base+"/v1/discussion", agent, ""); code != http.StatusCreated {
		t.Fatalf("el agente abre: %d %v", code, obj)
	}
}
