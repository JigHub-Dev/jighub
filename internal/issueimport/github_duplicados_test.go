package issueimport_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"jighub/internal/issueimport"
	"jighub/internal/store"
)

// GitHub: el original de un duplicado sale del comentario «Duplicate of #N» de quien triaja y, con token, de la cronología.
// Sin ninguno queda como «no se hará», se dice, y volver con un token lo pone sin repetir nada.
func TestGitHubDuplicates(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	t0 := time.Date(2024, 3, 1, 10, 0, 0, 0, time.UTC)
	i1 := ghIssue(1, "open", "", "original", 0, t0, t0)
	i2 := ghIssue(2, "closed", "duplicate", "con comentario", 1, t0.Add(time.Hour), t0.Add(time.Hour))
	i3 := ghIssue(3, "closed", "duplicate", "solo en la cronología", 0, t0.Add(2*time.Hour), t0.Add(2*time.Hour))
	e.fake.issues = []map[string]any{i1, i2, i3}
	front := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/graphql":
			var in struct {
				Variables struct {
					Number int `json:"number"`
				} `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&in)
			nodes := "[]"
			if in.Variables.Number == 3 {
				nodes = `[{"__typename":"MarkedAsDuplicateEvent","duplicate":{"number":3},"canonical":{"number":1,"repository":{"nameWithOwner":"Acme/App"}}}]`
			}
			_, _ = w.Write([]byte(`{"data":{"repository":{"issue":{"timelineItems":{"nodes":` + nodes + `}}}}}`))
		case r.URL.Path == "/repos/acme/app/issues/2/comments":
			_, _ = w.Write([]byte(`[{"id":21,"body":"Duplicate of #1","author_association":"MEMBER","user":{"login":"maint"},"created_at":"2024-03-01T11:00:00Z"},` +
				`{"id":22,"body":"Duplicate of #3","author_association":"NONE","user":{"login":"otro"},"created_at":"2024-03-01T11:05:00Z"}]`))
		default:
			e.fake.handle(w, r)
		}
	}))
	defer front.Close()
	e.fake.srv.URL, e.mgr.GitHubBase = front.URL, front.URL
	original := func(number int32) int32 {
		t.Helper()
		got, err := e.q.GetIssue(ctx, store.GetIssueParams{ProjectID: e.proj.ID, Number: number})
		if err != nil {
			t.Fatal(err)
		}
		if got.DuplicateOf == nil {
			return 0
		}
		return *got.DuplicateOf
	}
	r := e.run(t, issueimport.StartInput{IncludeClosed: true})
	if r.Status != issueimport.Done || r.Created != 3 {
		t.Fatalf("resumen = %+v", r)
	}
	if original(2) != 1 || original(3) != 0 {
		t.Fatalf("sin token: #2 de %d, #3 de %d", original(2), original(3))
	}
	if all := strings.Join(r.Omitted, "\n"); !strings.Contains(all, "el original de 1 issues cerrados como duplicados") {
		t.Fatalf("fuera = %q", all)
	}
	again := e.run(t, issueimport.StartInput{IncludeClosed: true, Token: "ghp_prueba"})
	if again.Created != 0 || original(3) != 1 || original(2) != 1 {
		t.Fatalf("con token: %+v, #3 de %d", again, original(3))
	}
}
