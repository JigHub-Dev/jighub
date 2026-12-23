package approvals_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Cambiar de nombre no convierte lo propio en ajeno: lo que jig anotó con el nombre de antes sigue siendo de la cuenta.
func TestRenombrarNoDejaAprobarLoPropio(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-renombrar", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "nuria", DisplayName: "nuria"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	now, err := q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "nurita", ID: u.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "nuria", Subject: u.ID, RenamedBy: &u.ID}); err != nil {
		t.Fatal(err)
	}
	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	held := jigd.Approval{ID: "A1", State: "pending", Agent: "nuria", CreatedMs: time.Now().UnixMilli()}
	if st, err := rule.Standing(ctx, p, authz.ActorOf(now), held); err != nil || !st.Own {
		t.Errorf("aprobar lo que entró con el nombre de antes: propio=%v (%v)", st.Own, err)
	}
	if got, err := rule.CanWithdraw(ctx, p, authz.ActorOf(now), held); err != nil || !got {
		t.Errorf("retirar lo suyo: %v (%v)", got, err)
	}
}
