package issueimport

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/issues"
)

func TestWeightAndLockedThreadsAreRead(t *testing.T) {
	var gl glIssue
	if err := json.Unmarshal([]byte(`{"iid":1,"title":"a","state":"opened","weight":5,"discussion_locked":true}`), &gl); err != nil {
		t.Fatal(err)
	}
	got := (&GitLab{}).neutral(gl)
	if got.Estimate == nil || *got.Estimate != 5 || !got.Locked {
		t.Errorf("GitLab: %+v", got)
	}
	var gh ghIssue
	if err := json.Unmarshal([]byte(`{"number":1,"title":"a","state":"open","locked":true,"active_lock_reason":"too heated"}`), &gh); err != nil {
		t.Fatal(err)
	}
	if got := (&GitHub{}).neutral(gh); !got.Locked || got.LockReason != "acalorado" {
		t.Errorf("GitHub: %+v", got)
	}
	var gt gtIssue
	if err := json.Unmarshal([]byte(`{"number":1,"title":"a","state":"open","is_locked":true}`), &gt); err != nil {
		t.Fatal(err)
	}
	if got := (&Gitea{}).neutral(gt); !got.Locked || got.Estimate != nil {
		t.Errorf("Gitea: %+v", got)
	}
}

func TestStatusLabelsPickTheColumn(t *testing.T) {
	for want, names := range map[string][]string{
		"":       {"bug", "review-needed", "doingo"},
		"doing":  {"bug", "workflow::Doing"},
		"review": {"in progress", "status: in review"},
	} {
		var labels []issues.ImportLabel
		for _, n := range names {
			labels = append(labels, issues.ImportLabel{Name: n})
		}
		if got := labelColumn(labels); got != want {
			t.Errorf("%v: %q, quería %q", names, got, want)
		}
	}
}

func TestGiteaIssueReactions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/issues/7/reactions") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("X-Total-Count", "3")
		_, _ = io.WriteString(w, `[{"content":"+1"},{"content":"+1"},{"content":"desconocida"}]`)
	}))
	t.Cleanup(srv.Close)
	g := NewGitea("", GiteaProject{Server: "https://git.ejemplo.test", Path: "acme/app"})
	g.Base = srv.URL
	got, err := g.IssueReactions(context.Background(), Issue{Number: 7})
	if err != nil || got["+1"] != 2 || len(got) != 1 {
		t.Fatalf("reacciones %v %v", got, err)
	}
}

func TestCSVStatusAndPriority(t *testing.T) {
	f := mustCSV(t, "Summary,Status,Priority\nUno,In Progress,High\nDos,In Review,No priority\nTres,Done,Low\n")
	table, err := f.table(f.Propose(), csvNow())
	if err != nil || len(table.rows) != 3 {
		t.Fatalf("filas: %+v %v", table.rows, err)
	}
	r := table.rows
	if r[0].column != "doing" || r[0].priority != "High" || r[1].column != "review" || r[1].priority != "" || r[2].column != "" || r[2].open {
		t.Errorf("filas: %+v", r)
	}
}

func TestGitLabDuplicateLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/notes") {
			_, _ = io.WriteString(w, `[{"id":1,"system":false,"body":"marked this issue as a duplicate of #9"},{"id":2,"system":true,"body":"marked this issue as a duplicate of #4"}]`)
			return
		}
		_, _ = io.WriteString(w, `[]`)
	}))
	t.Cleanup(srv.Close)
	g := NewGitLab("glpat-prueba", GitLabProject{Server: "https://gitlab.ejemplo.test", Path: "acme/app"})
	g.Base = srv.URL
	got, err := g.links(context.Background(), Issue{Number: 7, rel: linkHint{duplicate: true}})
	if err != nil || len(got.list) != 1 || !got.list[0].duplicate || got.list[0].from != 7 || got.list[0].to != 4 {
		t.Fatalf("enlaces %+v %v", got, err)
	}
}
