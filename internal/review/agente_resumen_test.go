package review_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/review"
	"jighub/internal/store"
)

// El visto bueno de un agente se ve y dice quién responde por él, pero no deja el cambio «revisado»: eso es de una persona. Un
// reparo suyo abierto sí cuenta; resuelto, tampoco da el cambio por revisado.
func TestLaRevisionDeUnAgenteNoCuentaComoLaDeUnaPersona(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jighub", Name: "jighub", JigdProject: "jighub-agentes", Visibility: "private"})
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
	ana, bea, carla := person("ana"), person("bea"), person("carla")
	bot, err := q.CreateAgent(ctx, store.CreateAgentParams{Handle: "revisor", DisplayName: "revisor", ResponsibleUserID: &bea.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 3, Parent: 2, Kind: "land", Agent: ana.Handle, Motive: "m", Task: "t", Folder: "f", LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	proj := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "jighub"}
	svc := review.New(q, conv.New(pool, q))
	robot := conv.Actor{Kind: "agent", UserID: &bot.ID, Name: bot.Handle}
	state := func() review.Summary {
		m, err := svc.Summaries(ctx, proj, []uint64{3})
		if err != nil {
			t.Fatal(err)
		}
		return m[3]
	}
	filtered := func(want string) int {
		txs, err := q.TrunkTxsByReview(ctx, store.TrunkTxsByReviewParams{ProjectID: p.ID, Upto: 10, Want: want, N: 10})
		if err != nil {
			t.Fatal(err)
		}
		return len(txs)
	}

	if _, err := svc.Add(ctx, proj, "jighub", 3, robot, "ok", ""); err != nil {
		t.Fatal(err)
	}
	if s := state(); s.State() != "sin-revisar" || s.AgentOK != 1 || s.Label() != "Solo la revisó un agente" {
		t.Fatalf("solo un agente: %+v %s", s, s.Label())
	}
	if filtered("revisado") != 0 || filtered("sin-revisar") != 1 {
		t.Error("el filtro del Tronco lo da por revisado")
	}
	items, err := svc.List(ctx, proj, 3)
	if err != nil || len(items) != 1 || !items[0].AgentKind || items[0].Responsible != "bea" {
		t.Fatalf("lista: %v %+v", err, items)
	}
	r, err := svc.Add(ctx, proj, "jighub", 3, robot, "concern", "falta un caso")
	if err != nil {
		t.Fatal(err)
	}
	if s := state(); s.State() != "con-reparos" {
		t.Errorf("con un reparo de agente: %s", s.State())
	}
	if _, err := q.ResolveReview(ctx, store.ResolveReviewParams{ID: r.ID, ResolvedBy: &ana.Handle}); err != nil {
		t.Fatal(err)
	}
	if s := state(); s.State() != "sin-revisar" {
		t.Errorf("reparo de agente resuelto: %s", s.State())
	}
	if _, err := svc.Add(ctx, proj, "jighub", 3, conv.Actor{Kind: "user", UserID: &carla.ID, Name: carla.Handle}, "ok", ""); err != nil {
		t.Fatal(err)
	}
	if s := state(); s.State() != "revisado" || filtered("revisado") != 1 {
		t.Errorf("con el de una persona: %s", s.State())
	}
}
