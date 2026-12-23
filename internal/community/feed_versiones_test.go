package community_test

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/community"
)

func TestFeedReleasesFromWhatIsFollowedOrWatched(t *testing.T) {
	e := newEnv(t)
	release := func(tag string, tx int64, by uuid.UUID, ago time.Duration, state string, withdrawn bool) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, `
			INSERT INTO releases (project_id, tag, tx, title, state, created_by, created_by_id, published_at, withdrawn_at)
			VALUES ($1, $2, $3, $2 || ' título', $4, 'ana', $5,
			        CASE WHEN $4 = 'published' THEN now() - make_interval(secs => $6) END, CASE WHEN $7::boolean THEN now() END)`,
			e.proj.ID, tag, tx, state, by, ago.Seconds(), withdrawn); err != nil {
			t.Fatal(err)
		}
	}
	release("v1", 1, e.ana.ID, 2*time.Hour, "published", false)
	release("v2", 2, e.bot.ID, time.Hour, "published", false)
	release("v3", 3, e.ana.ID, time.Hour, "draft", false)
	release("v4", 4, e.ana.ID, time.Hour, "published", true)

	in := community.FeedInput{Viewer: e.beto.ID, Visible: []uuid.UUID{e.proj.ID}, Limit: 20}
	tags := func(in community.FeedInput) []string {
		t.Helper()
		items, _, err := e.svc.Feed(e.ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range items {
			if it.Kind == community.ItemRelease {
				out = append(out, it.Tag)
			}
		}
		return out
	}
	want := func(what string, in community.FeedInput, expected ...string) {
		t.Helper()
		got := tags(in)
		if len(got) != len(expected) {
			t.Fatalf("%s: %v, se esperaba %v", what, got, expected)
		}
		for i := range got {
			if got[i] != expected[i] {
				t.Fatalf("%s: %v, se esperaba %v", what, got, expected)
			}
		}
	}
	want("sin seguir ni observar", in)
	in.Watched = []uuid.UUID{e.proj.ID}
	want("observado: publicadas y no retiradas, la más nueva primero", in, "v2", "v1")
	in.Watched, in.OrgIDs, in.OrgProjects = nil, []uuid.UUID{e.org.ID}, []uuid.UUID{e.proj.ID}
	want("organización seguida", in, "v2", "v1")
	in.OrgIDs, in.OrgProjects = nil, nil
	ana := acct(e.ana)
	ana.UserIDs = []uuid.UUID{e.ana.ID}
	in.Accounts = []community.FeedAccount{ana}
	want("cuenta seguida: solo lo que ella creó", in, "v1")
	in.Accounts, in.Watched, in.Kind = nil, []uuid.UUID{e.proj.ID}, community.AuthorAgent
	want("solo agentes", in, "v2")
	in.Kind, in.Only = "", community.ItemWork
	want("otra clase", in)
	in.Only, in.NoReleases = "", true
	want("quien las pone aparte", in)
	in.NoReleases, in.Visible = false, nil
	want("sin verlo no sale", in)
}
