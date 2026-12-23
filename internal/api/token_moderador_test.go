package api_test

import (
	"context"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Un token que solo puede comentar no hereda lo que su dueño tiene por mantener el proyecto (D36): ni escribe en un hilo
// bloqueado ni, siendo de la administración sin rol en él, se salta los límites de participación.
func TestTokenDeSoloComentarNoHeredaLaModeracion(t *testing.T) {
	f := setup(t)
	f.withIssues()
	ctx := context.Background()
	az := authz.New(f.q)
	access := func(ctx context.Context, u store.User, p store.Project) (bool, bool) {
		if az.Can(ctx, authz.ActorOf(u), authz.ProjectSettings, authz.ProjectRes(p)) {
			return true, true
		}
		return az.Member(ctx, authz.ActorOf(u), authz.ProjectRes(p)), false
	}
	svc := community.New(f.pool, f.q)
	svc.SetAccess(access)
	f.a.SetCommunity(api.CommunityTools{Com: svc, Access: access})
	if err := f.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: f.org.ID, ProjectID: f.pub.ID, UserID: &f.ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	root, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "raiz", DisplayName: "Raíz"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, "UPDATE users SET is_instance_admin = true WHERE id = $1", root.ID); err != nil {
		t.Fatal(err)
	}
	if root, err = f.q.GetUser(ctx, root.ID); err != nil {
		t.Fatal(err)
	}

	base := "/api/v1/projects/acme/abierto/issues"
	full := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment, authz.ProjectLand, authz.ProjectSettings)
	only := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectComment)
	send := func(what, method, path, tok, body string, want int) {
		t.Helper()
		if code, obj, _ := f.send(method, path, tok, body); code != want {
			t.Errorf("%s: %d, se esperaba %d: %v", what, code, want, obj)
		}
	}
	send("abrir", "POST", base, full, `{"title":"Base"}`, 201)
	send("bloquear", "PATCH", base+"/1", full, `{"locked":true}`, 200)
	send("comentar en bloqueado, solo comentar", "POST", base+"/1/comments", only, `{"body":"hola"}`, 403)
	send("reaccionar en bloqueado, solo comentar", "POST", base+"/1/reactions", only, `{"emoji":"+1"}`, 403)
	send("comentar en bloqueado con ajustes", "POST", base+"/1/comments", full, `{"body":"cierro"}`, 201)
	send("desbloquear", "PATCH", base+"/1", full, `{"locked":false}`, 200)

	if _, err := svc.SetLimit(ctx, f.pub, f.ana, community.LimitMembersOnly, "24h", 0, "oleada"); err != nil {
		t.Fatal(err)
	}
	send("miembro con token corto bajo límite", "POST", base+"/1/comments", only, `{"body":"sigo"}`, 201)
	send("administración sin rol, solo comentar", "POST", base+"/1/comments", f.token(t, root, root, authz.ProjectRead, authz.ProjectComment), `{"body":"x"}`, 403)
	send("administración sin rol, sin la casilla", "POST", base+"/1/comments", f.token(t, root, root, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings), `{"body":"y"}`, 403)
	send("administración sin rol, con ajustes", "POST", base+"/1/comments", f.token(t, root, root, authz.ProjectRead, authz.ProjectComment, authz.ProjectSettings, authz.InstanceManage), `{"body":"y"}`, 201)
}
