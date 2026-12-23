package accounts_test

import (
	"context"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

// Aceptar da el rol y es de quien es dueño del proyecto: ni quien pide ni un lector se lo dan.
func TestAceptarUnaPeticionDeAcceso(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.RequestProjectAccess(ctx, e.caller(e.outsider), e.proj, authz.RoleContributor, ""); err == nil {
		t.Fatal("pidió acceso a un proyecto que no ve")
	}
	if _, err := e.pool.Exec(ctx, "UPDATE projects SET visibility = 'public' WHERE id = $1", e.proj.ID); err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProjectByID(ctx, e.proj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RequestProjectAccess(ctx, e.caller(e.outsider), p, authz.RoleContributor, "para ayudar"); err != nil {
		t.Fatal(err)
	}
	rows, err := e.svc.AccessRequests(ctx, e.caller(e.owner), p)
	if err != nil || len(rows) != 1 {
		t.Fatalf("lista: %d %v", len(rows), err)
	}
	for name, who := range map[string]accounts.Caller{"quien pide": e.caller(e.outsider), "un lector": e.caller(e.reader)} {
		if _, err := e.svc.ApproveAccessRequest(ctx, who, p, rows[0].ID, "", nil); err == nil {
			t.Errorf("%s se dio el acceso", name)
		}
	}
	if _, err := e.svc.ApproveAccessRequest(ctx, e.caller(e.owner), p, rows[0].ID, authz.RoleOwner, nil); err == nil {
		t.Error("aceptar nombró dueño")
	}
	if _, err := e.svc.ApproveAccessRequest(ctx, e.caller(e.owner), p, rows[0].ID, "", nil); err != nil {
		t.Fatal(err)
	}
	have, err := authz.New(e.q).ProjectRole(ctx, authz.ActorOf(e.outsider), authz.ProjectRes(p))
	if err != nil || have != authz.RoleContributor {
		t.Errorf("rol = %v %v", have, err)
	}
	if rows, _ := e.svc.AccessRequests(ctx, e.caller(e.owner), p); len(rows) != 0 {
		t.Error("la petición sigue pendiente")
	}
}
