package community_test

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
)

func TestFeedNewProjectsFromFollowedAccounts(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET created_by = $2 WHERE id = $1`, e.proj.ID, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	ana := acct(e.ana)
	ana.UserIDs = []uuid.UUID{e.ana.ID}
	in := community.FeedInput{Viewer: e.beto.ID, Visible: []uuid.UUID{e.proj.ID}, Accounts: []community.FeedAccount{ana}, Limit: 20, Only: community.ItemProject}
	created := func(in community.FeedInput) []community.FeedItem {
		t.Helper()
		items, _, err := e.svc.Feed(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return items
	}
	if got := created(in); len(got) != 1 || got[0].ProjectID != e.proj.ID || got[0].Who != "ana" || got[0].ActorID != e.ana.ID {
		t.Fatalf("lo que creó una cuenta seguida: %+v", got)
	}
	// Si la organización también se sigue, sale una sola vez.
	in.OrgIDs = []uuid.UUID{e.org.ID}
	if got := created(in); len(got) != 1 {
		t.Fatalf("sin repetir: %+v", got)
	}
	in.OrgIDs, in.Visible = nil, nil
	if got := created(in); len(got) != 0 {
		t.Fatalf("sin verlo no sale: %+v", got)
	}
}
