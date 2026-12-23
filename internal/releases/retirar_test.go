package releases_test

import (
	"context"
	"testing"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/labels"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Una versión retirada sigue ahí, pero deja de ser la última; restaurada, vuelve a contar.
func TestRetirarUnaVersion(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	cs := conv.New(pool, q)
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	svc := releases.New(q, fakeJig{}, trunks.New(q, &markJig{}), labels.New(q, cs), t.TempDir())
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	for tag, tx := range map[string]uint64{"v1.0": 4, "v1.1": 6} {
		if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: tag, Tx: tx, Publish: true}); err != nil {
			t.Fatal(err)
		}
	}
	latest := func() string {
		t.Helper()
		rel, err := svc.Latest(ctx, p.ID)
		if err != nil || rel == nil {
			t.Fatalf("última: %v %v", rel, err)
		}
		return rel.Tag
	}
	if _, err := svc.Withdraw(ctx, p, who, "v1.1", "  "); !releases.IsUserError(err) {
		t.Fatalf("sin motivo: %v", err)
	}
	rel, err := svc.Withdraw(ctx, p, who, "v1.1", "pierde datos")
	if err != nil || rel.Withdrawn.IsZero() || rel.WithdrawnReason != "pierde datos" || latest() != "v1.0" {
		t.Fatalf("retirada: %+v %v", rel, err)
	}
	if _, err := svc.SetLatest(ctx, p, who, "v1.1", true); !releases.IsUserError(err) {
		t.Fatalf("una retirada no se fija como última: %v", err)
	}
	// Un agente frena (retirar), pero no suelta lo que ya está retirado.
	bot := trunks.Actor{Kind: "agent", ID: &ana.ID, Name: "bot", ResponsibleID: &ana.ID}
	if _, err := svc.Restore(ctx, p, bot, "v1.1"); !releases.IsForbidden(err) {
		t.Fatalf("un agente volvió a ofrecerla: %v", err)
	}
	if got, err := svc.Get(ctx, p.ID, "v1.1"); err != nil || got.Withdrawn.IsZero() {
		t.Fatalf("la negativa la restauró: %+v %v", got, err)
	}
	// Ni la vuelve a ofrecer con otra etiqueta en el mismo @N, publicando de una o desde un borrador.
	if _, err := svc.Create(ctx, p, cp, bot, 6, releases.Input{Tag: "v1.2", Tx: 6, Publish: true}); !releases.IsForbidden(err) {
		t.Fatalf("un agente la publicó con otra etiqueta: %v", err)
	}
	if _, err := svc.Create(ctx, p, cp, bot, 6, releases.Input{Tag: "v1.2", Tx: 6}); err != nil {
		t.Fatalf("el borrador sí: %v", err)
	}
	if _, err := svc.Publish(ctx, p, cp, bot, "v1.2"); !releases.IsForbidden(err) {
		t.Fatalf("un agente publicó el borrador: %v", err)
	}
	if rel, err = svc.Restore(ctx, p, who, "v1.1"); err != nil || !rel.Withdrawn.IsZero() || latest() != "v1.1" {
		t.Fatalf("restaurada: %+v %v", rel, err)
	}
	if _, err := svc.Restore(ctx, p, who, "v1.1"); !releases.IsUserError(err) {
		t.Fatalf("no estaba retirada: %v", err)
	}
}
