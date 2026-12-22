package live

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// El bucle de una fila termina, y olvida su estado, cuando la fila desaparece.
func TestElBucleParaCuandoLaFilaDesaparece(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	w := &Watcher{Q: q, JD: jigd.New("/nonexistent/jigd.sock"), Fast: 20 * time.Millisecond, Slow: 20 * time.Millisecond}
	if !w.start(p.ID) || w.start(p.ID) {
		t.Fatal("un bucle por fila")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.runProject(ctx, p)
	}()
	time.Sleep(100 * time.Millisecond)
	if _, err := q.DeleteProjectsByJigdName(ctx, store.DeleteProjectsByJigdNameParams{OrgID: org.ID, JigdProject: "jig", Ids: []uuid.UUID{p.ID}}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("el bucle siguió sin su fila")
	}
	if !w.start(p.ID) || len(w.state) != 0 {
		t.Errorf("quedó estado: %v", w.state)
	}
}
