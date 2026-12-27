package migrate

import (
	"context"
	"net/http"
	"testing"
)

// Las etiquetas sin versión y la historia se leen de la API del repositorio.
func TestGitLabTagsAndHistory(t *testing.T) {
	f := newGLFake(t)
	f.routes["/repository/tags"] = glPaged(1, []map[string]any{
		{"name": "v1", "commit": map[string]any{"id": "aaa"}}, {"name": "v2", "commit": map[string]any{"id": "bbb"}},
	})
	f.routes["/repository/commits"] = func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("ref_name") != "bbb" {
			t.Errorf("se pide la historia desde la punta: %s", r.URL.RawQuery)
		}
		glJSON(w, []map[string]any{{"id": "bbb", "parent_ids": []string{"aaa"}}, {"id": "aaa", "parent_ids": []string{}}})
	}
	g := f.provider(t, "")
	tags, err := g.Tags(context.Background())
	if err != nil || len(tags) != 2 || tags["v2"] != "bbb" {
		t.Fatalf("etiquetas: %v %v", tags, err)
	}
	parents := map[string][]string{}
	if err := g.History(context.Background(), "bbb", func(c string, p []string) { parents[c] = p }); err != nil || len(parents) != 2 || parents["bbb"][0] != "aaa" {
		t.Fatalf("historia: %v %v", parents, err)
	}
}

// Un comentario de línea trae a cuál contesta y, si comentaba el diff de hoy, el trozo que comentaba.
func TestGitLabLineCommentsKeepThreadAndCode(t *testing.T) {
	f := newGLFake(t)
	note := func(id int, at string, sha string) map[string]any {
		return map[string]any{"id": id, "body": "n", "type": "DiffNote", "created_at": at,
			"position": map[string]any{"new_path": "a.go", "new_line": 3, "head_sha": sha}}
	}
	f.routes["/merge_requests"] = glPaged(10, []map[string]any{{"iid": 1, "title": "t", "state": "merged", "sha": "h1"}})
	f.routes["/merge_requests/1/notes"] = glPaged(10, []map[string]any{
		note(10, "2024-01-01T00:00:00Z", "h1"), note(11, "2024-01-02T00:00:00Z", "h1"), note(12, "2024-01-03T00:00:00Z", "viejo"),
	})
	f.routes["/merge_requests/1/discussions"] = glPaged(10, []map[string]any{
		{"notes": []map[string]any{{"id": 10}, {"id": 11}}}, {"notes": []map[string]any{{"id": 12}}},
	})
	f.routes["/merge_requests/1/diffs"] = glPaged(10, []map[string]any{
		{"new_path": "a.go", "old_path": "a.go", "diff": "@@ -1,3 +1,4 @@\n uno\n-dos\n+DOS\n+tres\n cuatro\n"},
	})
	g := f.provider(t, glTestToken)
	if err := g.PullRequests(context.Background(), func(PullRequest) error { return nil }); err != nil {
		t.Fatal(err)
	}
	got, err := g.Conversation(context.Background(), 1)
	if err != nil || len(got) != 3 {
		t.Fatalf("notas: %+v %v", got, err)
	}
	if got[0].Hunk != "@@ -1,3 +1,4 @@\n uno\n-dos\n+DOS\n+tres" || got[0].HunkLine != 3 || got[1].ReplyTo != 10 || got[1].Hunk != "" || got[2].Hunk != "" || got[2].ReplyTo != 0 {
		t.Fatalf("hilo y código: %+v", got)
	}
}

// Los hitos del grupo también se piden.
func TestGitLabAsksForGroupMilestones(t *testing.T) {
	f := newGLFake(t)
	asked := ""
	f.routes["/milestones"] = func(w http.ResponseWriter, r *http.Request) {
		asked = r.URL.Query().Get("include_ancestors")
		glJSON(w, []map[string]any{})
	}
	if err := f.provider(t, "").Milestones(context.Background(), func(Milestone) error { return nil }); err != nil || asked != "true" {
		t.Fatalf("include_ancestors=%q %v", asked, err)
	}
}
