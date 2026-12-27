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
	in := community.FeedInput{Viewer: e.beto.ID, Visible: []uuid.UUID{e.proj.ID}, Accounts: []community.FeedAccount{acct(e.ana)}, Limit: 20}
	created := func(in community.FeedInput) []community.FeedItem {
		t.Helper()
		var out []community.FeedItem
		for _, it := range mustFeed(t, e, in) {
			if it.Kind == community.ItemProject {
				out = append(out, it)
			}
		}
		return out
	}
	if got := created(in); len(got) != 1 || got[0].ProjectID != e.proj.ID {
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
