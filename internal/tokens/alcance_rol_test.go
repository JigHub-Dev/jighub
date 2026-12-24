package tokens_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// De un proyecto público solo lleva alcance quien tiene un rol en él, por las cuatro vías que lo reparten: el canje
// nombrándolo, el canje con `all:`, `jig login` (su aprobación calcula el alcance con ProjectScopes y ProjectCap) y la
// identidad de CI.
func TestAlcancePublicoPideRol(t *testing.T) {
	c := newCIEnv(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	otra, err := c.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	must(err)
	propia, err := c.q.CreateProject(ctx, store.CreateProjectParams{OrgID: c.org.ID, Slug: "propia", Name: "propia", JigdProject: "propia", Visibility: "public"})
	must(err)
	plaza, err := c.q.CreateProject(ctx, store.CreateProjectParams{OrgID: otra.ID, Slug: "plaza", Name: "plaza", JigdProject: "otra.plaza", Visibility: "public"})
	must(err)
	must(c.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: c.org.ID, ProjectID: propia.ID, UserID: &c.person.ID, Role: "maintainer"}))
	must(c.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: c.org.ID, ProjectID: propia.ID, UserID: &c.agent.ID, Role: "contributor"}))

	raw := c.pat(t, c.person, c.person, []authz.Action{authz.ProjectRead, authz.ProjectLand})
	canje := func(pedido string) (string, *tokens.OAuthError) {
		resp, oe := c.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = pedido })
		if oe != nil {
			return "", oe
		}
		return c.verify(t, resp.AccessToken).Scope, nil
	}
	// limite es lo que aprueba `jig login` cuando la persona elige esos dos proyectos.
	limite := authz.TokenScope{Pending: true, Born: time.Now(), Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true},
		ProjectIDs: map[uuid.UUID]bool{propia.ID: true, plaza.ID: true}}
	login := func(cuenta store.User) string {
		scopes, err := c.ex.ProjectScopes(ctx, authz.ActorOf(cuenta).WithToken(limite))
		must(err)
		return strings.Join(scopes, " ")
	}
	// alcanza dice si el token lleva algo de ese proyecto de jig.
	alcanza := func(scope, proyecto string) bool { return strings.Contains(scope, "project:"+proyecto+":") }

	// Sin rol en «otra.plaza»: por ninguna vía. Con rol en «propia»: por todas.
	if _, oe := canje("project:otra.plaza:read"); oe == nil || oe.Code != "invalid_scope" {
		t.Errorf("canje sin rol: %v", oe)
	}
	for _, pedido := range []string{"", "project:propia:read", "all:read"} {
		if s, oe := canje(pedido); oe != nil || !alcanza(s, "propia") || alcanza(s, "otra.plaza") {
			t.Errorf("canje %q: %v %s", pedido, oe, s)
		}
	}
	for _, cuenta := range []store.User{c.person, c.agent} {
		if s := login(cuenta); !alcanza(s, "propia") || alcanza(s, "otra.plaza") {
			t.Errorf("jig login de %s: %s", cuenta.Handle, s)
		}
	}
	_, err = c.acc.CreateCITrust(ctx, c.caller(c.person), accounts.CITarget{Org: c.org, Project: &propia}, c.input())
	must(err)
	ci := func() (string, *tokens.OAuthError) {
		resp, oe := c.swap(c.tok(t, nil), func(r *tokens.ExchangeRequest) { r.Project = propia.Slug })
		if oe != nil {
			return "", oe
		}
		return c.verify(t, resp.AccessToken).Scope, nil
	}
	if s, oe := ci(); oe != nil || !alcanza(s, "propia") {
		t.Errorf("CI con rol: %v %s", oe, s)
	}

	// El mismo agente, ya sin rol en el público que cubre su política.
	_, err = c.pool.Exec(ctx, "DELETE FROM project_roles WHERE user_id = $1 AND project_id = $2", c.agent.ID, propia.ID)
	must(err)
	if s, oe := ci(); oe == nil {
		t.Errorf("CI sin rol: %s", s)
	}
	if s := login(c.agent); s != "" {
		t.Errorf("jig login del agente sin rol: %s", s)
	}

	// Y la persona, en cuanto tiene rol en «otra.plaza», lo recibe.
	must(c.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: otra.ID, ProjectID: plaza.ID, UserID: &c.person.ID, Role: "reader"}))
	for _, pedido := range []string{"project:otra.plaza:read", "all:read"} {
		if s, oe := canje(pedido); oe != nil || !alcanza(s, "otra.plaza") {
			t.Errorf("canje %q con rol: %v %s", pedido, oe, s)
		}
	}
	if s := login(c.person); !alcanza(s, "otra.plaza") {
		t.Errorf("jig login con rol: %s", s)
	}
}
