package releases_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// Un borrador programado sale a su hora y solo entonces; cancelado, o con otra hora, lo que ya se había leído no publica.
func TestPublicarAUnaHora(t *testing.T) {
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
	if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "v1.0", Tx: 4}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	with := releases.ScheduledWith{By: ana.ID}
	if _, err := svc.Schedule(ctx, p, who, "v1.0", now, now, with); !releases.IsUserError(err) {
		t.Fatalf("una hora pasada: %v", err)
	}
	if _, err := svc.Schedule(ctx, p, who, "v1.0", now.Add(time.Hour), now, with); err != nil {
		t.Fatal(err)
	}
	if due, err := svc.DueReleases(ctx, now); err != nil || len(due) != 0 {
		t.Fatalf("antes de hora: %+v %v", due, err)
	}
	old, err := svc.DueReleases(ctx, now.Add(2*time.Hour))
	if err != nil || len(old) != 1 || old[0].With.By != ana.ID {
		t.Fatalf("a la hora: %+v %v", old, err)
	}
	if _, err := svc.Unschedule(ctx, p, who, "v1.0"); err != nil {
		t.Fatal(err)
	}
	if _, done, err := svc.PublishDue(ctx, p, cp, who, old[0]); err != nil || done {
		t.Fatalf("cancelado no sale: %v %v", done, err)
	}

	if _, err := svc.Schedule(ctx, p, who, "v1.0", now.Add(time.Hour), now, with); err != nil {
		t.Fatal(err)
	}
	due, _ := svc.DueReleases(ctx, now.Add(2*time.Hour))
	if err := svc.GiveUp(ctx, due[0], "ya no puede"); err != nil {
		t.Fatal(err)
	}
	rel, err := svc.Get(ctx, p.ID, "v1.0")
	if err != nil || !rel.Draft || !rel.PublishAt.IsZero() || rel.PublishError != "ya no puede" {
		t.Fatalf("no salió y lo dice: %+v %v", rel, err)
	}

	if _, err := svc.Schedule(ctx, p, who, "v1.0", now.Add(time.Hour), now, with); err != nil {
		t.Fatal(err)
	}
	due, _ = svc.DueReleases(ctx, now.Add(2*time.Hour))
	out, done, err := svc.PublishDue(ctx, p, cp, who, due[0])
	if err != nil || !done || out.Draft || !out.PublishAt.IsZero() {
		t.Fatalf("publicado: %+v %v %v", out, done, err)
	}
	if out.CloseMilestone {
		t.Fatalf("sin pedirlo no cierra hito: %+v", out)
	}

	// La casilla de cerrar el hito se guarda con la hora y llega a quien publica.
	if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "v1.1", Tx: 5}); err != nil {
		t.Fatal(err)
	}
	closing := releases.ScheduledWith{By: ana.ID, CloseMilestone: true}
	if rel, err := svc.Schedule(ctx, p, who, "v1.1", now.Add(time.Hour), now, closing); err != nil || !rel.CloseMilestone {
		t.Fatalf("programada: %+v %v", rel, err)
	}
	due, _ = svc.DueReleases(ctx, now.Add(2*time.Hour))
	out, done, err = svc.PublishDue(ctx, p, cp, who, due[0])
	if err != nil || !done || !out.CloseMilestone {
		t.Fatalf("publicada cerrando su hito: %+v %v %v", out, done, err)
	}
}

// downJig es markJig sin poder leer los marcadores.
type downJig struct {
	markJig
	down bool
}

func (j *downJig) Markers(ctx context.Context, project string) (jigd.MarkersResult, error) {
	if j.down {
		return jigd.MarkersResult{}, errors.New("jig no contesta")
	}
	return j.markJig.Markers(ctx, project)
}

// Un jig que no contesta a la hora no es una negativa: la publicación sigue programada y sale en otra pasada.
func TestPublicarAUnaHoraSinJig(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app", Visibility: "public"})
	ana, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	cp := conv.Project{ID: p.ID, OrgID: org.ID, OrgSlug: "equipo", Slug: "app"}
	jig := &downJig{}
	svc := releases.New(q, fakeJig{}, trunks.New(q, jig), labels.New(q, conv.New(pool, q)), t.TempDir())
	who := trunks.Actor{Kind: "user", ID: &ana.ID, Name: "ana", ResponsibleID: &ana.ID}
	if _, err := svc.Create(ctx, p, cp, who, 6, releases.Input{Tag: "v1.0", Tx: 4}); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	if _, err := svc.Schedule(ctx, p, who, "v1.0", now.Add(time.Hour), now, releases.ScheduledWith{By: ana.ID}); err != nil {
		t.Fatal(err)
	}
	due, err := svc.DueReleases(ctx, now.Add(2*time.Hour))
	if err != nil || len(due) != 1 {
		t.Fatalf("a la hora: %+v %v", due, err)
	}
	jig.down = true
	if _, done, err := svc.PublishDue(ctx, p, cp, who, due[0]); err == nil || done || releases.IsUserError(err) {
		t.Fatalf("sin jig: %v %v", done, err)
	}
	jig.down = false
	if out, done, err := svc.PublishDue(ctx, p, cp, who, due[0]); err != nil || !done || out.Draft {
		t.Fatalf("al volver: %+v %v %v", out, done, err)
	}
}
