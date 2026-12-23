package api_test

import (
	"testing"

	"jighub/internal/authz"
)

func init() {
	const path = "/api/v1/projects/{org}/{project}/access-requests"
	escrituras["POST "+path] = struct{ api, web string }{"project.comment", "una persona, para sí, en un proyecto que ve"}
	escrituras["DELETE "+path] = struct{ api, web string }{"project.comment", "la propia petición"}
}

// Se pide lo que se ve y para sí; la lista es de quien mantiene. Un proyecto que no se ve contesta como el que no existe.
func TestAPIPedirAccesoAUnProyecto(t *testing.T) {
	m := withAccounts(t)
	m.project(t, "cerrado")
	const path = "/api/v1/projects/acme/abierto/access-requests"
	fuera := m.token(t, m.out, m.out, authz.ProjectRead, authz.ProjectComment)
	olga := m.token(t, m.olga, m.olga, authz.ProjectRead, authz.ProjectSettings)

	if code, _, _ := m.send("POST", "/api/v1/projects/acme/cerrado/access-requests", fuera, `{"role":"contributor"}`); code != 404 {
		t.Errorf("un proyecto que no ve: %d", code)
	}
	if code, _, _ := m.send("POST", path, m.token(t, m.bot, m.ana, authz.ProjectRead, authz.ProjectComment), `{"role":"contributor"}`); code != 403 {
		t.Errorf("un agente: %d", code)
	}
	if code, obj, _ := m.send("POST", path, fuera, `{"role":"owner"}`); code != 400 {
		t.Errorf("pedir dueño: %d %v", code, obj)
	}
	if code, obj, _ := m.send("POST", path, fuera, `{"role":"contributor","note":"para arreglar la guía"}`); code != 201 {
		t.Fatalf("pedir: %d %v", code, obj)
	}
	if code, _, _ := m.send("POST", path, fuera, `{"role":"contributor"}`); code != 409 {
		t.Errorf("pedir dos veces: %d", code)
	}
	if code, _, _ := m.send("GET", path, fuera, ""); code != 403 {
		t.Errorf("la lista la ve quien pide: %d", code)
	}
	if code, obj, _ := m.send("GET", path, olga, ""); code != 200 {
		t.Errorf("la dueña no ve la lista: %d %v", code, obj)
	}
	// Retirar es solo de la propia.
	if code, _, _ := m.send("DELETE", path, m.token(t, m.beto, m.beto, authz.ProjectRead, authz.ProjectComment), ""); code != 404 {
		t.Errorf("retirar la de otra: %d", code)
	}
	if code, _, _ := m.send("DELETE", path, fuera, ""); code != 204 {
		t.Errorf("retirar: %d", code)
	}
}
