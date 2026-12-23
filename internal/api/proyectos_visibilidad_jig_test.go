package api_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// D21: con el mismo proyecto de jig en otra organización que no lo publica, la respuesta no puede decir solo «público».
func TestPublicarAvisaSiJigSigueCerrado(t *testing.T) {
	m := withAccounts(t)
	ctx := context.Background()
	other, err := m.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.q.CreateProject(ctx, store.CreateProjectParams{OrgID: other.ID, Slug: "cerrado", Name: "Cerrado", JigdProject: "cerrado", Visibility: "private",
		CreatedBy: &m.olga.ID}); err != nil {
		t.Fatal(err)
	}
	m.projectRole(t, m.priv, m.ana, "owner")
	code, body := sendAs(m.h, jhSession(m.ana, authz.ProjectRead, authz.ProjectVisibility), "PUT", "/api/v1/projects/acme/cerrado/visibility", `{"visibility":"public"}`)
	if code != 200 || !strings.Contains(body, `"closed_in_jig":true`) {
		t.Fatalf("publicar con jig cerrado: %d %s", code, body)
	}
}
