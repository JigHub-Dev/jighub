package community_test

import (
	"strings"
	"testing"

	"jighub/internal/store"
)

func TestForYouSuggestsFromWhatIsFollowedAndSaysWhy(t *testing.T) {
	e := newEnv(t)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(e.ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	project := func(slug, visibility string, topics ...string) store.Project {
		t.Helper()
		p, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE projects SET topics = $2, listed = true WHERE id = $1`, p.ID, append([]string{}, topics...))
		return p
	}
	exec(`UPDATE projects SET topics = ARRAY['compiladores'], listed = true WHERE id = $1`, e.proj.ID)
	byTopic := project("por-tema", "public", "agentes")
	byStar := project("por-estrella", "public")
	shared := project("afin", "public", "compiladores")
	project("sin-relacion", "public", "cocina")
	project("secreto", "private", "agentes")

	suggested := func() map[string]string {
		t.Helper()
		found, err := e.svc.ForYou(e.ctx, e.beto.ID, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range found {
			var slug string
			if err := e.pool.QueryRow(e.ctx, `SELECT slug FROM projects WHERE id = $1`, f.ID).Scan(&slug); err != nil {
				t.Fatal(err)
			}
			out[slug] = strings.Join(f.Reasons, ". ")
		}
		return out
	}
	if got := suggested(); len(got) != 0 {
		t.Fatalf("sin seguir ni destacar nada: %v", got)
	}
	exec(`INSERT INTO topic_follows (user_id, topic) VALUES ($1, 'agentes')`, e.beto.ID)
	exec(`INSERT INTO follows (follower_id, followee_user_id) VALUES ($1, $2)`, e.beto.ID, e.ana.ID)
	exec(`INSERT INTO stars (project_id, user_id) VALUES ($1, $2)`, byStar.ID, e.ana.ID)
	exec(`INSERT INTO stars (project_id, user_id) VALUES ($1, $2)`, e.proj.ID, e.beto.ID)
	got := suggested()
	want := map[string]string{
		byTopic.Slug: "Del tema agentes, que sigues",
		byStar.Slug:  "Lo destacó @ana, a quien sigues",
		shared.Slug:  "Comparte temas con lo que destacas u observas: compiladores",
	}
	if len(got) != len(want) {
		t.Fatalf("lo destacado, lo privado y lo sin relación no salen: %v", got)
	}
	for slug, why := range want {
		if got[slug] != why {
			t.Fatalf("%s: %q, se esperaba %q", slug, got[slug], why)
		}
	}
	// Quien oculta su perfil no se nombra.
	exec(`UPDATE users SET profile_hidden = true WHERE id = $1`, e.ana.ID)
	if got := suggested(); got[byStar.Slug] != "" {
		t.Fatalf("perfil oculto: %v", got)
	}
	// Lo de una organización propia no es descubrir.
	if err := e.q.UpsertOrgMember(e.ctx, store.UpsertOrgMemberParams{OrgID: e.org.ID, UserID: e.beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if got := suggested(); len(got) != 0 {
		t.Fatalf("de la organización propia: %v", got)
	}
}
