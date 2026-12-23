package web_test

import (
	"context"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Quien solo es de un proyecto no sabe desde cuándo no se conecta la máquina que prueba otro, aunque pueda cerrar el issue.
func TestLastSeenRunnerIsForMembersOfThatProject(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.get(t, "/equipo/jig/tronco")
	ctx := rls.Maintenance(context.Background(), "prueba")
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	jig, err := e.q.ProjectBySlug(ctx, store.ProjectBySlugParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	otro, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "otro", Name: "Otro", JigdProject: "otro", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	carla, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "carla", DisplayName: "Carla"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: jig.ID, UserID: &carla.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	ref := vbase.ProjectRef{Org: org, Project: jig}
	aqui := issues.LandLink{ProjectID: jig.ID}
	fuera := issues.LandLink{ProjectID: otro.ID, Project: "otro"}
	if !e.srv.VeMaquinaForTest(ctx, ref, &carla, aqui, false) {
		t.Fatal("es de jig: ve la de jig")
	}
	if e.srv.VeMaquinaForTest(ctx, ref, &carla, fuera, true) {
		t.Fatal("no es de otro: no ve la suya")
	}
	if e.srv.VeMaquinaForTest(ctx, ref, nil, fuera, false) {
		t.Fatal("sin cuenta no se ve")
	}
}
