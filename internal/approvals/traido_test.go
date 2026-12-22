package approvals_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
)

// heldPull deja un proyecto con algo traído del original que la zona retiene como A1, con «autor» entre quienes pusieron algo.
func heldPull(t *testing.T) (q *store.Queries, p store.Project, user func(handle, role string) store.User) {
	t.Helper()
	ctx := context.Background()
	q = store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err = q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-traido", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	user = func(handle, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	if _, err := q.InsertUpstreamPull(ctx, store.InsertUpstreamPullParams{ProjectID: p.ID, OriginProjectID: uuid.New(), FromTx: 1, ToTx: 2,
		Approval: "A1", Contributors: []string{"autor"}, Motive: heldMotive, Excluded: []string{}}); err != nil {
		t.Fatal(err)
	}
	return q, p, user
}

const heldMotive = "Trae lo nuevo del original"

// pulledBy cuenta las filas que dirían quién puso algo en el @tx con ese motivo.
func pulledBy(t *testing.T, q *store.Queries, p store.Project, tx int64, motive string) int {
	t.Helper()
	rows, err := q.ListUpstreamContributorsByTx(context.Background(), store.ListUpstreamContributorsByTxParams{ProjectID: p.ID, Tx: tx, Motive: motive})
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

// Lo traído del original que una zona retenía consta con su @N al aprobarlo, sin que nadie tenga que mirar el derivado.
func TestAprobarApuntaConQueCambioEntroLoTraido(t *testing.T) {
	ctx := context.Background()
	q, p, user := heldPull(t)
	mara := user("mara", "maintainer")
	fj := &jigUnaAprobacion{state: "pending"}
	fj.alDecidir = func() { fj.fields = map[string]any{"state": "landed", "tx": 7} }
	svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t)}
	if _, err := svc.Decide(ctx, authz.ActorOf(mara), p, "A1", true, "", ""); err != nil {
		t.Fatal(err)
	}
	// Con otro motivo: solo puede salir por el @N.
	if n := pulledBy(t, q, p, 7, "otro"); n != 1 {
		t.Fatalf("apuntado: %d", n)
	}
}

// Rechazado o retirado, no queda nada apuntado: un cambio posterior con el mismo motivo no hereda a esos autores.
func TestRechazarORetirarBorraLoTraidoRetenido(t *testing.T) {
	ctx := context.Background()
	for _, withdraw := range []bool{false, true} {
		q, p, user := heldPull(t)
		ana, mara := user("ana", "contributor"), user("mara", "maintainer")
		if n := pulledBy(t, q, p, 9, heldMotive); n != 1 {
			t.Fatalf("antes: %d", n)
		}
		fj := &jigUnaAprobacion{state: "pending"}
		svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t)}
		var err error
		if withdraw {
			_, err = svc.Withdraw(ctx, authz.ActorOf(ana), p, "A1", "")
		} else {
			_, err = svc.Decide(ctx, authz.ActorOf(mara), p, "A1", false, "no", "")
		}
		if err != nil {
			t.Fatal(err)
		}
		if n := pulledBy(t, q, p, 9, heldMotive); n != 0 {
			t.Errorf("retirar %v: quedan %d", withdraw, n)
		}
	}
}
