package migrate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"jighub/internal/issueimport"
)

// Las etiquetas sin versión, la historia, y el código, el hilo y los adjuntos de los comentarios de un pull request.
func TestGiteaTagsHistoryAndLineComments(t *testing.T) {
	const id = "01234567-89ab-cdef-0123-456789abcdef"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		out := `[]`
		switch r.URL.Path {
		case "/api/v1/repos/o/r/tags":
			out = `[{"name":"v1","commit":{"sha":"aaa"}}]`
		case "/api/v1/repos/o/r/commits":
			out = `[{"sha":"bbb","parents":[{"sha":"aaa"}]}]`
		case "/api/v1/repos/o/r/issues/1/comments":
			out = `[{"id":5,"body":"","created_at":"2024-01-01T00:00:00Z","assets":[{"name":"a.log","uuid":"` + id + `"}]}]`
		case "/api/v1/repos/o/r/pulls/1/reviews":
			out = `[{"id":11,"state":"COMMENT","body":"x","comments_count":2,"submitted_at":"2024-01-02T00:00:00Z"}]`
		case "/api/v1/repos/o/r/pulls/1/reviews/11/comments":
			out = `[{"id":21,"body":"a","path":"m.go","original_position":3,"diff_hunk":"@@ -1,3 +1,1 @@","created_at":"2024-01-02T00:00:00Z"},` +
				`{"id":22,"body":"b","path":"m.go","original_position":3,"created_at":"2024-01-03T00:00:00Z"}]`
		}
		_, _ = w.Write([]byte(out))
	}))
	defer srv.Close()
	g := &Gitea{gt: issueimport.NewGitea("", issueimport.GiteaProject{Server: srv.URL, Path: "o/r"})}
	ctx := context.Background()
	if tags, err := g.Tags(ctx); err != nil || tags["v1"] != "aaa" {
		t.Fatalf("etiquetas: %v %v", tags, err)
	}
	parents := map[string][]string{}
	if err := g.History(ctx, "bbb", func(c string, p []string) { parents[c] = p }); err != nil || len(parents["bbb"]) != 1 {
		t.Fatalf("historia: %v %v", parents, err)
	}
	got, err := g.Conversation(ctx, 1)
	if err != nil || len(got) != 4 {
		t.Fatalf("conversación: %+v %v", got, err)
	}
	file, root, reply := got[0], got[2], got[3]
	if file.ID != 5 || root.Side != "LEFT" || root.Line != 3 || root.Hunk == "" || root.ReplyTo != 0 || reply.ReplyTo != 21 {
		t.Fatalf("comentarios: %+v", got)
	}
}
