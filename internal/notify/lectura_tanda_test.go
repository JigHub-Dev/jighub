package notify_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Leer los proyectos de una vez (Load) no cambia lo que cada uno puede ver: ni con un token recortado, ni en un proyecto
// privado, ni en uno que no existe.
func TestCargarDeUnaVezNoCambiaLosPermisos(t *testing.T) {
	ctx, q, org, p, users := setup(t)
	private := map[string]store.Project{}
	for _, slug := range []string{"suyo", "ajeno"} {
		pr, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		if err != nil {
			t.Fatal(err)
		}
		private[slug] = pr
	}
	ana := users[1]
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: private["suyo"].ID, UserID: &ana.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	outsider, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "fuera", DisplayName: "Fuera"})
	if err != nil {
		t.Fatal(err)
	}
	ids := []uuid.UUID{p.ID, private["suyo"].ID, private["ajeno"].ID, uuid.New()}
	limited := authz.ActorOf(ana).WithToken(authz.TokenScope{ProjectIDs: map[uuid.UUID]bool{p.ID: true},
		Permissions: map[authz.Action]bool{authz.UserRead: true}})
	for name, actor := range map[string]authz.Actor{"dueña": authz.ActorOf(users[0]), "miembro": authz.ActorOf(ana),
		"de fuera": authz.ActorOf(outsider), "token de un proyecto": limited} {
		one, all := notify.NewReader(q), notify.NewReader(q)
		all.Load(ctx, actor, ids)
		for _, kind := range []notify.Kind{notify.KindProposal, notify.KindDependency, notify.KindHeld} {
			for i, id := range ids {
				want := one.ShowsToToken(ctx, actor, string(kind), &id, nil)
				if got := all.ShowsToToken(ctx, actor, string(kind), &id, nil); got != want {
					t.Errorf("%s, proyecto %d, %s: de una vez %v, uno por uno %v", name, i, kind, got, want)
				}
			}
		}
	}
	r := notify.NewReader(q)
	r.Load(ctx, authz.ActorOf(ana), ids)
	mine, theirs := private["suyo"].ID, private["ajeno"].ID
	if !r.ShowsToToken(ctx, authz.ActorOf(ana), string(notify.KindProposal), &mine, nil) ||
		r.ShowsToToken(ctx, authz.ActorOf(ana), string(notify.KindProposal), &theirs, nil) {
		t.Error("cargando de una vez, ana no ve justo su proyecto privado")
	}
}
