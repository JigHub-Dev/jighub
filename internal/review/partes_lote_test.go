package review_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

type lecturas struct {
	store.DBTX
	n *int
}

func (l lecturas) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	*l.n++
	return l.DBTX.Query(ctx, sql, args...)
}

func (l lecturas) QueryRow(ctx context.Context, sql string, args ...any) pgx.Row {
	*l.n++
	return l.DBTX.QueryRow(ctx, sql, args...)
}

// Quién tiene parte, preguntado de una vez, es lo mismo que preguntarlo de uno en uno (OwnChange) y no consulta por cada
// nombre que ha trabajado en el proyecto.
func TestQuienTieneParteNoConsultaPorCadaNombre(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	must(err)
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-partes", Visibility: "private"})
	must(err)
	team, err := q.CreateTeam(ctx, store.CreateTeamParams{OrgID: org.ID, Slug: "nucleo", Name: "Núcleo"})
	must(err)
	person := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		must(err)
		must(q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "contributor"}))
		return u
	}
	ana, bea, carla := person("anita"), person("bea"), person("carla")
	_, err = q.RenameUserHandle(ctx, store.RenameUserHandleParams{NewHandle: "ana", ID: ana.ID})
	must(err)
	must(q.AddRenamedName(ctx, store.AddRenamedNameParams{Kind: "user", Slug: "anita", Subject: ana.ID, RenamedBy: &ana.ID}))
	for _, u := range []store.User{ana, carla} {
		must(q.AddTeamMember(ctx, store.AddTeamMemberParams{TeamID: team.ID, OrgID: org.ID, UserID: u.ID}))
	}
	agent := func(h string, of store.User) store.User {
		u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleUserID: &of.ID})
		must(err)
		return u
	}
	robot := agent("robot", bea)
	agent("ayudante", ana)
	agent("revisor", carla)
	// Lo escribió el agente de bea, con ana declarada por el nombre que tenía antes.
	old := "anita"
	must(q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Parent: 0, Kind: "land", Agent: "robot", Human: &old,
		Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}))
	link := func(to store.User, names ...string) {
		_, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: names, UserID: to.ID, CreatedBy: ana.ID})
		must(err)
	}
	link(robot, "enlazado")
	link(carla, "amigo")
	var lanes []review.Person
	for i := range 50 {
		name := "carril-" + strconv.Itoa(i)
		lanes = append(lanes, review.Person{Name: name, Kind: "agent"})
		if i < 10 {
			link(robot, name)
		}
	}

	var n int
	svc := review.New(store.New(lecturas{pool, &n}), conv.New(pool, q))
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	people, err := svc.Candidates(ctx, proj)
	must(err)
	for _, name := range []string{"anita/sub", "robot/sub", "Enlazado/sub", "amigo"} {
		people = append(people, review.Person{Name: name, Kind: "agent"})
	}
	ask := func(extra ...review.Person) (map[string]bool, []review.Person, int) {
		all := append(slices.Clone(people), extra...)
		n = 0
		party, err := svc.Parties(ctx, proj, 1, all)
		must(err)
		return party, all, n
	}
	_, _, few := ask(lanes[0], lanes[1], lanes[10], lanes[11])
	party, all, many := ask(lanes...)
	if many != few {
		t.Errorf("con %d nombres más: %d consultas; antes %d", len(lanes)-4, many, few)
	}
	for _, c := range all {
		own, err := svc.OwnChange(ctx, proj, 1, conv.Actor{Kind: c.Kind, UserID: c.UserID, Name: c.Name})
		must(err)
		if got := party[strings.ToLower(c.Name)]; got != own {
			t.Errorf("%s: de una vez %v, de uno en uno %v", c.Name, got, own)
		}
	}
	for name, want := range map[string]bool{"ana": true, "bea": true, "carla": false, "robot": true, "ayudante": true, "revisor": false,
		"anita/sub": true, "robot/sub": true, "enlazado/sub": true, "amigo": false, "carril-0": true, "carril-10": false} {
		if party[name] != want {
			t.Errorf("parte de %s: %v", name, party[name])
		}
	}

	// Al equipo se le sigue pidiendo solo a quien no tiene parte.
	asked, err := svc.RequestTeam(ctx, proj, 1, conv.Actor{Kind: "user", UserID: &bea.ID, Name: "bea"}, "equipo/nucleo", "", false,
		func(store.User) bool { return true })
	must(err)
	if !slices.Equal(asked, []string{"carla"}) {
		t.Errorf("se pidió a %v", asked)
	}
}
