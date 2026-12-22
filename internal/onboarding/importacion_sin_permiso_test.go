package onboarding_test

import (
	"os"
	"sync"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/onboarding"
	"jighub/internal/rls"
)

// Si quien pidió una importación deja de poder crear proyectos en la organización con ella ya en marcha, lo importado no queda
// público ni a su nombre.
func TestImportarSinPermisoQuedaPrivado(t *testing.T) {
	e := newEnv(t)
	ctx := e.ctx
	root, _ := os.MkdirTemp("", "jhg")
	t.Cleanup(func() { os.RemoveAll(root) })
	gs := serveGit(t, sampleRepo(t, root), "")
	imp, err := e.svc.StartImport(ctx, e.caller(e.owner), onboarding.ImportRequest{Org: e.org, URL: gs.URL + "/demo.git", Visibility: authz.VisPublic, History: true})
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	gs.onHit = func() { // la primera petición del clon llega después de haber mirado el permiso
		once.Do(func() {
			if _, err := e.svc.Pool.Exec(ctx, `DELETE FROM org_members WHERE org_id = $1 AND user_id = $2`, e.org.ID, e.owner.ID); err != nil {
				t.Error(err)
			}
		})
	}
	if err := e.svc.Run(rls.WithOrg(ctx, e.org.ID), imp.ID, true); err != nil {
		t.Fatal(err)
	}
	got := e.importState(imp.ID)
	if got.ProjectID == nil {
		t.Fatalf("estado final: %s %q", got.State, got.Error)
	}
	p, err := e.q.GetProjectByID(ctx, *got.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Visibility != authz.VisPrivate || p.CreatedBy != nil {
		t.Fatalf("proyecto registrado: %+v", p)
	}
	if role, _ := e.svc.Authz.ProjectRole(ctx, authz.ActorOf(e.owner), authz.ProjectRes(p)); role == authz.RoleOwner {
		t.Errorf("quien ya no está quedó de dueño")
	}
}
