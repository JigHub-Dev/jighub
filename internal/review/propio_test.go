package review_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/autoria"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// Nadie da el visto bueno a lo suyo: ni el agente que lo escribió, ni quien responde por él, ni otro agente suyo. Un reparo sí.
func TestElVistoBuenoLoDaOtraPersona(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub-propio", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	person := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	ana, bea := person("ana"), person("bea")
	agent := func(h string, of store.User) store.User {
		u, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: h, DisplayName: h, ResponsibleUserID: &of.ID})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	robot, otroDeAna, deBea := agent("robot", ana), agent("ayudante", ana), agent("revisor", bea)
	land := func(tx int64, by string) {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: by, Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	land(3, "robot")
	land(4, "ana")
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	cs := conv.New(pool, q)
	svc := review.New(q, cs)
	actor := func(u store.User) conv.Actor {
		return conv.Actor{Kind: map[bool]string{true: "agent", false: "user"}[u.Kind == "agent"], UserID: &u.ID, Name: u.Handle}
	}

	for _, c := range []struct {
		tx  uint64
		who store.User
		own bool
	}{
		{3, robot, true}, {3, ana, true}, {3, otroDeAna, true}, {3, bea, false}, {3, deBea, false},
		{4, ana, true}, {4, robot, true}, {4, bea, false},
	} {
		_, err := svc.Add(ctx, proj, "jighub", c.tx, actor(c.who), "ok", "")
		if c.own && !errors.Is(err, review.ErrOwnChange) || !c.own && err != nil {
			t.Errorf("ok de %s sobre @%d: %v", c.who.Handle, c.tx, err)
		}
	}
	if _, err := svc.Add(ctx, proj, "jighub", 3, actor(ana), "concern", "esto no es lo que pedí"); err != nil {
		t.Errorf("un reparo sobre lo propio: %v", err)
	}

	// Quien solo unió (o aplicó la sugerencia de otra persona) no es parte: jig lo guarda como agente y al autor como persona.
	author := "ana"
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 5, Parent: 4, Kind: "land", Agent: "bea", Human: &author, Motive: "Unir (propuesta #1 de @ana)", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := autoria.Registrar(ctx, q, p.ID, 5, ana.ID, bea.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who store.User
		own bool
	}{{ana, true}, {robot, true}, {bea, false}} {
		_, err := svc.Add(ctx, proj, "jighub", 5, actor(c.who), "ok", "")
		if c.own && !errors.Is(err, review.ErrOwnChange) || !c.own && err != nil {
			t.Errorf("ok de %s sobre lo que unió bea: %v", c.who.Handle, err)
		}
	}

	// Un reparo propio resuelto por quien lo puso no deja el cambio como revisado.
	land(6, "ana")
	own, err := svc.Add(ctx, proj, "jighub", 6, actor(ana), "concern", "falta algo")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Resolve(ctx, proj, "jighub", own.ID, actor(ana), "ya está"); err != nil {
		t.Fatal(err)
	}
	if sums, err := svc.Summaries(ctx, proj, []uint64{6}); err != nil || sums[6].State() != "sin-revisar" {
		t.Errorf("reparo propio resuelto: %+v %v", sums[6], err)
	}

	// Quien editó la sugerencia y además la aplicó escribió parte de ella: que la aplicara no lo libra.
	unida := func(tx int64, motive string) {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "bea", Human: &author, Motive: motive, Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	unida(7, "Aplica la sugerencia de @ana en a.go:1 (comentada en @3, aplicada por @bea), editada por @bea")
	if err := autoria.Registrar(ctx, q, p.ID, 7, ana.ID, bea.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Add(ctx, proj, "jighub", 7, actor(bea), "ok", ""); !errors.Is(err, review.ErrOwnChange) {
		t.Errorf("ok de quien editó la sugerencia y la aplicó: %v", err)
	}

	// Sin `merged_tx` (retenida por una zona) la propuesta se reconoce por el motivo; lo traído y retenido sin @N, también.
	dani, carla := person("dani"), person("carla")
	pr, err := q.InsertProposal(ctx, store.InsertProposalParams{ProjectID: p.ID, Number: 7, Title: "t", Trunk: "principal", BaseTx: 1,
		AuthorKind: "user", AuthorID: &ana.ID, AuthorName: "ana", AuthorDisplay: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertProposalRevision(ctx, store.InsertProposalRevisionParams{ProposalID: pr.ID, Rev: 1, BaseTx: 1, ByName: "dani"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertUpstreamPull(ctx, store.InsertUpstreamPullParams{ProjectID: p.ID, OriginProjectID: p.ID, FromTx: 1, ToTx: 2,
		Approval: "A1", Contributors: []string{"dani"}, Motive: "Trae lo nuevo del original", Excluded: []string{}}); err != nil {
		t.Fatal(err)
	}
	unida(8, "Unir m1 (propuesta #7 de @ana)")
	unida(9, "Trae lo nuevo del original")
	for _, tx := range []uint64{8, 9} {
		if _, err := svc.Add(ctx, proj, "jighub", tx, actor(dani), "ok", ""); !errors.Is(err, review.ErrOwnChange) {
			t.Errorf("ok de quien puso algo en @%d: %v", tx, err)
		}
		if _, err := svc.Add(ctx, proj, "jighub", tx, actor(carla), "ok", ""); err != nil {
			t.Errorf("ok de quien no puso nada en @%d: %v", tx, err)
		}
	}

	// Por lotes tampoco, y los comentarios siguen pendientes.
	sub := conv.Subject{Project: proj, Kind: "land", Key: "3"}
	if _, err := cs.AddComment(ctx, sub, actor(ana), conv.CommentInput{Body: "uno", Pending: true, Anchor: &conv.Anchor{Tx: 3, Path: "a.go", Side: "new", Line: 1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitBatch(ctx, proj, "jighub", 3, actor(ana), review.BatchOK, ""); !errors.Is(err, review.ErrOwnChange) {
		t.Errorf("enviar «revisado» sobre lo propio: %v", err)
	}
	if n, _ := cs.PendingCount(ctx, sub, ana.ID); n != 1 {
		t.Errorf("no debió publicarse nada: %d pendientes", n)
	}

	// Tampoco se le pide la revisión a quien es parte: ni persona, ni agente, ni su subagente sin cuenta.
	for _, u := range []store.User{ana, bea} {
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"robot", "ayudante"} {
		if _, _, err := svc.Request(ctx, proj, 3, actor(bea), name, ""); !errors.Is(err, review.ErrPartyReviewer) {
			t.Errorf("pedir revisión a %s: %v", name, err)
		}
	}
	if _, _, err := svc.Request(ctx, proj, 3, actor(bea), "ana", ""); !errors.Is(err, review.ErrPartyReviewer) {
		t.Errorf("pedir revisión a quien responde por el agente: %v", err)
	}
	if _, created, err := svc.Request(ctx, proj, 3, actor(ana), "revisor", ""); err != nil || !created {
		t.Errorf("pedir revisión a quien no es parte: %v %v", created, err)
	}
	people, err := svc.Candidates(ctx, proj)
	if err != nil {
		t.Fatal(err)
	}
	party, err := svc.Parties(ctx, proj, 3, append(people, review.Person{Name: "robot/sub", Kind: "agent"}))
	if err != nil {
		t.Fatal(err)
	}
	if !party["ana"] || !party["ayudante"] || !party["robot/sub"] || party["bea"] || party["revisor"] {
		t.Errorf("parte: %v", party)
	}
}
