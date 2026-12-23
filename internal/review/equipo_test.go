package review_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// A uno cualquiera del equipo: quien menos tiene pendiente y, a igualdad, por turnos; nunca quien escribió el cambio, quien
// responde por su agente, los agentes del equipo ni quien no puede revisarlo.
func TestPedirAUnoDelEquipo(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub-turnos", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	member := func(u store.User) store.User {
		if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "contributor"}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	person := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	ana, bea, carla, dora, zoe := member(person("ana")), member(person("bea")), member(person("carla")), member(person("dora")), member(person("zoe"))
	fuera := person("fuera")
	robot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	team := func(slug string, people ...store.User) {
		tm, err := q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org.ID, Slug: slug, Name: slug})
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range people {
			if err := q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: tm.ID, OrgID: org.ID, UserID: u.ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	team("nucleo", ana, bea, carla, zoe)
	team("solo", ana)
	for _, tx := range []int64{3, 4, 5} {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "robot", Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	svc := review.New(q, conv.New(pool, q))
	as := func(u store.User) conv.Actor { return conv.Actor{Kind: "user", UserID: &u.ID, Name: u.Handle} }
	may := func(u store.User) bool { return u.ID != zoe.ID }

	for _, c := range []struct {
		tx   uint64
		want []string
	}{
		{3, []string{"bea"}},   // ana responde por el agente que lo escribió; a igualdad, por nombre
		{3, nil},               // ya la tiene una del equipo: no se pide a otra
		{4, []string{"carla"}}, // carla no tiene nada pendiente
		{5, []string{"bea"}},   // a igualdad, a quien hace más que no se le pide
	} {
		got, err := svc.RequestTeam(ctx, proj, c.tx, as(dora), "equipo/nucleo", "", true, may)
		if err != nil || !slices.Equal(got, c.want) {
			t.Fatalf("@%d: %v %v, quería %v", c.tx, got, err, c.want)
		}
	}
	// A todos: solo quienes faltan y pueden.
	if got, err := svc.RequestTeam(ctx, proj, 3, as(dora), "equipo/nucleo", "", false, may); err != nil || !slices.Equal(got, []string{"carla"}) {
		t.Errorf("a todos: %v %v", got, err)
	}
	for _, c := range []struct {
		who  store.User
		team string
		want error
	}{
		{dora, "equipo/otro", review.ErrNoTeam},
		{dora, "otra/nucleo", review.ErrNoTeam},
		{fuera, "equipo/nucleo", review.ErrNoTeam},
		{dora, "equipo/solo", review.ErrNoneInTeam},
	} {
		if _, err := svc.RequestTeam(ctx, proj, 3, as(c.who), c.team, "", true, may); !errors.Is(err, c.want) {
			t.Errorf("%s pide a %s: %v", c.who.Handle, c.team, err)
		}
	}
	// El agente de una persona de la organización puede pedirlo, y sigue sin poder tocarle a su responsable.
	bot := conv.Actor{Kind: "agent", UserID: &robot.ID, Name: robot.Handle}
	if _, err := svc.RequestTeam(ctx, proj, 4, bot, "equipo/solo", "", true, may); !errors.Is(err, review.ErrNoneInTeam) {
		t.Errorf("el agente pide a su responsable: %v", err)
	}
}
