package review_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Un agente solo cierra los reparos que puso él y retira las solicitudes que hizo o le hicieron. Lo que contesta en el cambio
// avisa a quien puso cada reparo ajeno.
func TestUnAgenteNoSeQuitaRevisionesDeEnMedio(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub-agente", Visibility: "private"})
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
	ana, bea := person("ana"), person("bea")
	agent := func(h string) store.User {
		u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleUserID: &ana.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	robot, ayudante := agent("robot"), agent("ayudante")
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 3, Parent: 2, Kind: "land", Agent: "bea", Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	cs := conv.New(pool, q)
	svc := review.New(q, cs)
	asPerson := func(u store.User) conv.Actor { return conv.User(u.ID, u.Handle) }
	asAgent := func(u store.User) conv.Actor { return conv.Actor{Kind: "agent", UserID: &u.ID, Name: u.Handle} }
	concern := func(who conv.Actor) uuid.UUID {
		r, err := svc.Add(ctx, proj, "jighub", 3, who, "concern", "falta una prueba")
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	byAna, byRobot, byAyudante := concern(asPerson(ana)), concern(asAgent(robot)), concern(asAgent(ayudante))

	// Contestar en el cambio avisa a quien puso cada reparo ajeno, y a quien responde por el agente que lo puso.
	c, err := cs.AddComment(ctx, conv.Subject{Project: proj, Kind: "land", Key: "3"}, asAgent(robot), conv.CommentInput{Body: "corregido en @4"})
	if err != nil {
		t.Fatal(err)
	}
	sent, err := q.CommentNoticeRecipients(ctx, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	people, names := map[uuid.UUID]int{}, map[string]int{}
	for _, n := range sent {
		if n.RecipientUserID != nil {
			people[*n.RecipientUserID]++
		}
		if n.RecipientAgent != nil {
			names[*n.RecipientAgent]++
		}
	}
	if people[ana.ID] != 1 || names["ayudante"] != 1 || names["robot"] != 0 || len(sent) != 2 {
		t.Fatalf("avisos: personas %v, agentes %v", people, names)
	}

	// Ni el de una persona (aunque responda por él), ni el de otro agente de la misma persona, ni sin cuenta.
	for _, id := range []uuid.UUID{byAna, byAyudante} {
		if err := svc.Resolve(ctx, proj, "jighub", id, asAgent(robot), "corregido en @4"); !errors.Is(err, review.ErrNotYourConcern) {
			t.Fatalf("reparo ajeno: %v", err)
		}
	}
	if err := svc.Resolve(ctx, proj, "jighub", byRobot, conv.Agent("robot"), ""); !errors.Is(err, review.ErrNotYourConcern) {
		t.Fatalf("un agente sin cuenta: %v", err)
	}
	if err := svc.Resolve(ctx, proj, "jighub", byRobot, asAgent(robot), ""); err != nil {
		t.Fatalf("el suyo: %v", err)
	}
	// Las personas, los de cualquiera.
	if err := svc.Resolve(ctx, proj, "jighub", byAyudante, asPerson(ana), ""); err != nil {
		t.Fatalf("la responsable: %v", err)
	}
	if err := svc.Resolve(ctx, proj, "jighub", byAna, asPerson(bea), ""); err != nil {
		t.Fatalf("otra persona: %v", err)
	}

	request := func(who conv.Actor, to string) uuid.UUID {
		r, _, err := svc.Request(ctx, proj, 3, who, to, "")
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	toAna := request(asPerson(bea), "ana")
	if err := svc.Withdraw(ctx, proj, toAna, asAgent(robot)); !errors.Is(err, review.ErrNotYourRequest) {
		t.Fatalf("solicitud ajena: %v", err)
	}
	if err := svc.Withdraw(ctx, proj, request(asAgent(robot), "ayudante"), asAgent(robot)); err != nil {
		t.Fatalf("la que hizo él: %v", err)
	}
	if err := svc.Withdraw(ctx, proj, request(asPerson(ana), "robot"), asAgent(robot)); err != nil {
		t.Fatalf("la que le hicieron: %v", err)
	}
	if err := svc.Withdraw(ctx, proj, toAna, asPerson(ana)); err != nil {
		t.Fatalf("una persona: %v", err)
	}
}
