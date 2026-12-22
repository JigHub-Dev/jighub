package live_test

import (
	"context"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type jigDates struct{ jd *jigd.Client }

func (j jigDates) SetPublic(context.Context, string, string, bool) error { return nil }

func (j jigDates) Identify(ctx context.Context, project string) (accounts.JigPrint, error) {
	info, err := j.jd.ProjectInfo(ctx, project)
	return accounts.JigPrint{ID: info.ProjectID, CreatedMs: info.CreatedUnixMs}, err
}

// Borrado y vuelto a crear con el mismo nombre: el vigilante de la fila vieja no publica nada del nuevo con su id, y el de la
// fila nueva publica a los suyos (su estado va por fila, no por nombre).
func TestElVigilanteNoMezclaDosProyectosConElMismoNombre(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	member := func(slug, handle string) (store.Organization, store.User) {
		org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: slug, Name: slug})
		u, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
			t.Fatal(err)
		}
		return org, u
	}
	orgA, ana := member("equipo", "ana")
	orgB, bea := member("otra", "bea")
	f := &fake{created: time.Now().Add(-time.Hour).UnixMilli()}
	f.set(nil, "A1")
	jd := serve(t, f)
	acc := accounts.New(pool, authz.New(q))
	acc.Sink = jigDates{jd}
	w := &live.Watcher{Q: q, JD: jd, Hub: notify.New(q, nil, live.NewBus())}
	compare := func() {
		t.Helper()
		if _, err := acc.CompareWithJig(ctx); err != nil {
			t.Fatal(err)
		}
	}

	a, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: orgA.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	compare()
	if err := w.Step(ctx, a); err != nil {
		t.Fatal(err)
	}
	before := len(countKind(t, q, ana, "aprobacion"))
	if before != 1 {
		t.Fatalf("aviso de A: %d", before)
	}
	a, _ = q.GetProjectByID(ctx, a.ID)

	f.mu.Lock()
	f.created = time.Now().UnixMilli()
	f.mu.Unlock()
	f.set(map[string]any{"id": 9, "opened_ms": time.Now().UnixMilli(), "summary": "secreto de B", "suspects": []int{2}}, "B1")
	b, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: orgB.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	compare()
	if err := w.Step(ctx, a); err == nil {
		t.Error("el vigilante de A siguió con el proyecto de B")
	}
	if got := countKind(t, q, ana, "incidente"); len(got) != 0 {
		t.Errorf("A recibió avisos de B: %v", got)
	}
	if err := w.Step(ctx, b); err != nil {
		t.Fatal(err)
	}
	if len(countKind(t, q, bea, "incidente")) != 1 || len(countKind(t, q, bea, "aprobacion")) != 1 {
		t.Error("B no recibió los suyos")
	}
}
