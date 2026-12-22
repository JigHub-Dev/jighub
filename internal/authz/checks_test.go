package authz_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// project.checks es un permiso propio de token: lo lleva un contribuidor, no lo da project.land y no sube a un lector.
func TestProjectChecks(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	res := authz.ProjectRes(w.internal)
	if !authz.IsTokenGrantable(authz.ProjectChecks) || authz.ActionLabel(authz.ProjectChecks) != "Reportar estados de CI" {
		t.Fatal("project.checks va en los tokens, con su etiqueta")
	}
	scope := func(acts ...authz.Action) authz.TokenScope {
		m := map[authz.Action]bool{}
		for _, a := range acts {
			m[a] = true
		}
		return authz.TokenScope{ID: uuid.New(), Permissions: m}
	}
	contrib := authz.ActorOf(w.contrib)
	if !w.az.Can(ctx, contrib, authz.ProjectChecks, res) {
		t.Error("un contribuidor reporta checks")
	}
	if w.az.Can(ctx, authz.ActorOf(w.reader), authz.ProjectChecks, res) {
		t.Error("un lector no reporta checks")
	}
	if w.az.Can(ctx, authz.Anonymous(), authz.ProjectChecks, authz.ProjectRes(w.pub)) {
		t.Error("un anónimo no reporta checks, ni en un proyecto público")
	}
	onlyChecks := contrib.WithToken(scope(authz.ProjectRead, authz.ProjectChecks))
	if !w.az.Can(ctx, onlyChecks, authz.ProjectChecks, res) {
		t.Error("el token con project.checks reporta")
	}
	if w.az.Can(ctx, onlyChecks, authz.ProjectLand, res) {
		t.Error("project.checks no da project.land")
	}
	landOnly := contrib.WithToken(scope(authz.ProjectRead, authz.ProjectLand))
	if w.az.Can(ctx, landOnly, authz.ProjectChecks, res) {
		t.Error("project.land no da project.checks")
	}
}
