package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// withCommunity conecta la puerta de moderación: ana mantiene el proyecto, el resto no es de ahí.
func (f *fixture) withCommunity() *community.Service {
	svc := community.New(f.pool, f.q)
	access := func(_ context.Context, u store.User, _ store.Project) (bool, bool) {
		return u.ID == f.ana.ID, u.ID == f.ana.ID
	}
	svc.SetAccess(access)
	f.a.SetCommunity(api.CommunityTools{Com: svc, Access: access})
	return svc
}

func TestAPIEscriturasPasanPorLaPuertaDeModeracion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	svc := f.withCommunity()
	ctx := context.Background()
	base := "/api/v1/projects/acme/abierto"
	maint := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand)
	user := f.token(t, f.beto, f.beto, authz.ProjectRead, authz.ProjectComment)

	if code, obj, _ := f.send("POST", base+"/issues", maint, `{"title":"Base"}`); code != 201 {
		t.Fatalf("sin reglas se participa: %d %v", code, obj)
	}
	forbidden := func(step, want string) {
		t.Helper()
		for _, req := range [][3]string{
			{"POST", base + "/issues", `{"title":"Nuevo"}`},
			{"POST", base + "/issues/1/comments", `{"body":"hola"}`},
			{"POST", base + "/issues/1/reactions", `{"emoji":"+1"}`},
		} {
			code, obj, _ := f.send(req[0], req[1], user, req[2])
			if code != 403 || errCode(obj) != want {
				t.Fatalf("%s: %s %s debe ser 403 %s: %d %v", step, req[0], req[1], want, code, obj)
			}
		}
	}

	// Límite de interacción temporal: frena a quien no es del proyecto, no a quien lo mantiene.
	if _, err := svc.SetLimit(ctx, f.pub, f.ana, community.LimitMembersOnly, "24h", 0, "oleada de spam"); err != nil {
		t.Fatal(err)
	}
	forbidden("límite", "interaction_limited")
	if code, obj, _ := f.send("POST", base+"/issues/1/comments", maint, `{"body":"sigo aquí"}`); code != 201 {
		t.Fatalf("quien mantiene no cae en el límite: %d %v", code, obj)
	}
	if _, err := svc.LiftLimit(ctx, f.pub, f.ana); err != nil {
		t.Fatal(err)
	}
	if code, obj, _ := f.send("POST", base+"/issues/1/comments", user, `{"body":"vuelvo"}`); code != 201 {
		t.Fatalf("sin límite se vuelve a participar: %d %v", code, obj)
	}

	// Interruptor general: comentarios de fuera apagados.
	pol := community.DefaultPolicy()
	pol.CommentsNonMembers = false
	if _, err := svc.SetPolicy(ctx, f.pub, f.ana, pol); err != nil {
		t.Fatal(err)
	}
	forbidden("interruptor", "participation_closed")
	if _, err := svc.SetPolicy(ctx, f.pub, f.ana, community.DefaultPolicy()); err != nil {
		t.Fatal(err)
	}

	// Bloqueo del proyecto: puede leer, no escribir, tampoco editar lo propio.
	if err := f.q.BlockProjectUser(ctx, store.BlockProjectUserParams{ProjectID: f.pub.ID, UserID: f.beto.ID, Reason: "spam", CreatedBy: &f.ana.ID}); err != nil {
		t.Fatal(err)
	}
	forbidden("bloqueo", "blocked_in_project")
	if code, _, _ := f.send("GET", base+"/issues/1", user, ""); code != 200 {
		t.Fatalf("quien está bloqueado sigue leyendo: %d", code)
	}
}
