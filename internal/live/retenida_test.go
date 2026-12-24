package live_test

import (
	"context"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Una reversión retenida deja un solo aviso a quien puede decidir y se cierra cuando el tronco vuelve a verde o se decide.
func TestHeldRevertNotifiesOnceAndCloses(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &dobleAvisos{}
	jd := d.serve(t)
	step := func(held ...any) []string {
		t.Helper()
		d.mu.Lock()
		d.held = held
		d.mu.Unlock()
		// Un Watcher nuevo cada vez: como tras reiniciar.
		w := &live.Watcher{Q: q, JD: jd, Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
		var open []string
		for _, n := range countKind(t, q, owner, "reversion") {
			if n.Subject == notify.HeldSubject(2) && n.State != "hecha" {
				open = append(open, n.Href)
			}
		}
		return open
	}
	red := map[string]any{"tx": 2, "agent": "robot", "tests": []string{"pkg::TestCobro"}, "still_red": true}
	green := map[string]any{"tx": 2, "agent": "robot", "tests": []string{"pkg::TestCobro"}, "still_red": false}
	if got := step(red); len(got) != 1 {
		t.Fatalf("un aviso: %v", got)
	}
	if got := step(red); len(got) != 1 {
		t.Fatalf("sigue siendo uno: %v", got)
	}
	if got := step(green); len(got) != 0 {
		t.Fatalf("en verde se cierra: %v", got)
	}
}
