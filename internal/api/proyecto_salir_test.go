package api_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

func init() {
	escrituras["DELETE /api/v1/projects/{org}/{project}/membership"] = struct{ api, web string }{"project.leave", "salir uno mismo; con un token, project.leave marcado; ni agentes"}
}

// Salir pide la marca, solo quita lo propio y un proyecto que no se ve contesta como el que no existe.
func TestAPISalirDeProyecto(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	priv := m.project(t, "cerrado")
	if err := m.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: m.org.ID, ProjectID: priv.ID, UserID: &m.out.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/projects/acme/cerrado/membership"
	if code, _, _ := m.send("DELETE", path, m.token(t, m.beto, m.beto, authz.ProjectRead, authz.ProjectLeave), ""); code != 404 {
		t.Errorf("sin ver el proyecto: %d", code)
	}
	if code, _, _ := m.send("DELETE", path, m.token(t, m.out, m.out, authz.ProjectRead), ""); code != 403 {
		t.Errorf("sin la marca: %d", code)
	}
	fuera := m.token(t, m.out, m.out, authz.ProjectRead, authz.ProjectLeave)
	if code, obj, _ := m.send("DELETE", path, fuera, ""); code != 204 {
		t.Fatalf("salir: %d %v", code, obj)
	}
	if code, _, _ := m.send("DELETE", path, fuera, ""); code == 204 {
		t.Error("salió dos veces")
	}
	// El acceso de Ana sigue: nadie saca a otra cuenta.
	n, err := m.q.CountDirectRolesInOrg(ctx, store.CountDirectRolesInOrgParams{OrgID: m.org.ID, UserID: m.ana.ID})
	if err != nil || n != 1 {
		t.Errorf("acceso de ana: %d %v", n, err)
	}
}
