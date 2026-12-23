package review_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Con el reparto del equipo encendido la petición llega a cuantas diga, contando las que ya la tienen pendiente; por carga a
// quien menos tiene y por turno a quien hace más que no se le pide.
func TestRepartoDeRevisionesDeUnEquipo(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub-reparto", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	person := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	ana, bea, carla, dora := person("ana"), person("bea"), person("carla"), person("dora")
	tm, err := q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org.ID, Slug: "nucleo", Name: "nucleo"})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []store.User{ana, bea, carla} {
		if err := q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: tm.ID, OrgID: org.ID, UserID: u.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for _, tx := range []int64{3, 4, 5} {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "a", Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	rule := func(method string, count int) {
		if err := q.SetTeamReviewRule(ctx, org.ID, tm.ID, store.TeamReviewRule{Method: method, Count: count}); err != nil {
			t.Fatal(err)
		}
	}
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	svc := review.New(q, conv.New(pool, q))
	as := conv.Actor{Kind: "user", UserID: &dora.ID, Name: dora.Handle}
	ask := func(tx uint64, one bool) []string {
		got, err := svc.RequestTeam(ctx, proj, tx, as, "equipo/nucleo", "", one, func(store.User) bool { return true })
		if err != nil {
			t.Fatalf("@%d: %v", tx, err)
		}
		return got
	}

	rule(store.ReviewByLoad, 2)
	if got := ask(3, false); len(got) != 2 {
		t.Fatalf("a dos: %v", got)
	}
	if got := ask(3, false); len(got) != 0 {
		t.Errorf("ya cubierto: %v", got)
	}
	// Carla no tiene nada pendiente.
	if got := ask(4, true); len(got) != 1 || got[0] != "carla" {
		t.Errorf("a una: %v", got)
	}
	// Con una ya pedida, falta otra para llegar a dos.
	if got := ask(4, false); len(got) != 1 || got[0] == "carla" {
		t.Errorf("completar: %v", got)
	}

	// Por turno no cuenta cuánto tiene cada quien: ByLoad y Split solo se separan en eso.
	people := []store.User{ana, bea, carla}
	none := func(store.User) bool { return false }
	ordered, want, err := review.Split(ctx, q, store.TeamReviewRule{Method: store.ReviewByTurn, Count: 9}, people, none, false)
	if err != nil || want != 9 || len(ordered) != 3 {
		t.Fatalf("turno: %v %d %v", ordered, want, err)
	}
	var last uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT requested_user_id FROM review_requests ORDER BY created_at DESC LIMIT 1").Scan(&last); err != nil {
		t.Fatal(err)
	}
	if ordered[2].ID != last {
		t.Errorf("la última a la que se le pidió va al final: %v", ordered)
	}

	rule("", 1)
	if got := ask(5, false); len(got) != 3 {
		t.Errorf("apagado, a todo el equipo: %v", got)
	}
}
