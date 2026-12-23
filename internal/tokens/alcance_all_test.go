package tokens_test

import (
	"context"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// `all:<op>` alcanza también lo que aparezca después de firmar: solo sale para la persona que administra la instalación.
func TestAllSoloParaQuienAdministra(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	// La lista de jig que tiene jighub: solo un proyecto, que todos leen.
	x.ex.JigdProjects = func(context.Context) ([]string, error) { return []string{"abierto"}, nil }
	check := func(who, raw, asked, want string) {
		t.Helper()
		resp, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = asked })
		if oe != nil {
			t.Fatalf("%s pide %q: %v", who, asked, oe)
		}
		if got := x.verify(t, resp.AccessToken).Scope; got != want {
			t.Fatalf("%s pide %q: %q", who, asked, got)
		}
	}
	beto := x.pat(t, x.other, x.other, []authz.Action{authz.ProjectRead})
	// Ana crea un proyecto privado que esa lista todavía no trae: el token de Beto no lo cubre.
	secret, err := x.q.CreateProject(ctx, store.CreateProjectParams{OrgID: x.org.ID, Slug: "secreto", Name: "Secreto", JigdProject: "secreto", Visibility: "private"})
	must(err)
	must(x.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: secret.ID, UserID: &x.person.ID, Role: "contributor"}))
	check("Beto", beto, "", "project:abierto:read")
	check("Beto", beto, "all:read", "project:abierto:read")

	// El agente de quien administra tampoco lo lleva.
	must(x.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: x.person.ID, IsInstanceAdmin: true}))
	must(x.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: x.pub.ID, UserID: &x.agent.ID, Role: "contributor"}))
	agent := x.pat(t, x.agent, x.person, []authz.Action{authz.ProjectRead})
	check("el agente de Ana", agent, "", "project:abierto:read")
	check("el agente de Ana", agent, "all:read", "project:abierto:read")

	// Quien administra, sí.
	must(x.q.SetInstanceAdmin(ctx, store.SetInstanceAdminParams{ID: x.other.ID, IsInstanceAdmin: true}))
	check("Beto administrando, token sin la casilla", beto, "", "project:abierto:read")
	check("Beto administrando, token sin la casilla", beto, "all:read", "project:abierto:read")
	marked := x.pat(t, x.other, x.other, []authz.Action{authz.ProjectRead, authz.InstanceManage})
	check("Beto administrando", marked, "", "all:read project:abierto:read")
	check("Beto administrando", marked, "all:read", "all:read")
}
