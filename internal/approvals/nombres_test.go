package approvals_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Un carril sin cuenta no gana dueño porque alguien registre después su nombre: no puede retirar lo retenido (ni aprobarlo,
// que por parecido se sigue negando). Con la cuenta ya creada al hacerse el cambio, sí retira.
func TestUnNombreRegistradoDespuesNoRetira(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-nombres", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "carril", DisplayName: "carril"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	before := time.Now().Add(-time.Hour).UnixMilli()
	for _, c := range []struct {
		name    string
		created int64
		want    bool
	}{
		{"registrado después", before, false},
		{"sin fecha del cambio", 0, false},
		{"ya existía", time.Now().UnixMilli(), true},
	} {
		held := jigd.Approval{ID: "A1", State: "pending", Agent: "carril", CreatedMs: c.created}
		if got, err := rule.CanWithdraw(ctx, p, authz.ActorOf(u), held); err != nil || got != c.want {
			t.Errorf("%s: retirar %v (%v), se esperaba %v", c.name, got, err, c.want)
		}
		if st, err := rule.Standing(ctx, p, authz.ActorOf(u), held); err != nil || !st.Own {
			t.Errorf("%s: aprobarlo se le sigue negando: %v %v", c.name, st.Own, err)
		}
	}
	fj := &jigUnaAprobacion{state: "pending", fields: map[string]any{"agent": "carril", "created_unix_ms": before}}
	svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t)}
	if _, err := svc.Withdraw(ctx, authz.ActorOf(u), p, "A1", ""); !errors.Is(err, approvals.ErrNotYours) || len(fj.decided) != 0 {
		t.Errorf("retirar con un nombre registrado después: %v, jig recibió %v", err, fj.decided)
	}
}

// El corte es el primer cambio del carril, no solo el retenido: un miembro que registra el nombre con el carril ya andando no
// retira. Un vínculo de la organización manda: da el carril a su cuenta aunque sea posterior, y se lo quita a la que solo se
// llama igual.
func TestUnNombreRegistradoConElCarrilAndandoNoRetira(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-andando", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	member := func(handle string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: "maintainer"}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	late, owner := member("carril"), member("duena")
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Agent: "carril/sub-1", Motive: "m", Task: "t", Folder: "f",
		LandedAt: pgtype.Timestamptz{Time: time.Now().Add(-time.Hour), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	rule := approvals.Service{Q: q, Authz: authz.New(q)}
	held := jigd.Approval{ID: "A1", State: "pending", Agent: "carril", CreatedMs: time.Now().Add(time.Second).UnixMilli()}
	withdraws := func(when string, u store.User, want bool) {
		t.Helper()
		if got, err := rule.CanWithdraw(ctx, p, authz.ActorOf(u), held); err != nil || got != want {
			t.Errorf("%s: retirar %v (%v), se esperaba %v", when, got, err, want)
		}
	}
	withdraws("nombre registrado con el carril andando", late, false)
	if st, err := rule.Standing(ctx, p, authz.ActorOf(late), held); err != nil || !st.Own {
		t.Errorf("aprobarlo se le sigue negando: %v %v", st.Own, err)
	}
	link := func(u store.User) {
		t.Helper()
		if _, err := q.DeleteNameLinks(ctx, store.DeleteNameLinksParams{OrgID: org.ID, Names: []string{"carril"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{"carril"}, UserID: u.ID, CreatedBy: owner.ID}); err != nil {
			t.Fatal(err)
		}
	}
	link(late)
	withdraws("vinculado a su cuenta", late, true)
	link(owner)
	withdraws("vinculado a otra cuenta", late, false)
	withdraws("la cuenta vinculada", owner, true)
}
