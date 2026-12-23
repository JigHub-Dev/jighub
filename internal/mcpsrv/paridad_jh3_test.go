package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestListDeletedCommentsSinTextoNiRestaurar(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"data":[{"id":"c1","subject_kind":"land","subject_key":"7","deleted_by":"ana","deleted_at":"2026-12-01T10:00:00Z","purge_at":"2026-12-31T10:00:00Z"},{"id":"c2","subject_kind":"wiki","subject_key":"inicio","deleted_by":"beto","deleted_at":"2026-12-02T10:00:00Z"}],"next_cursor":"xx"}`, &seen)
	got, err := s.listDeletedComments(ctx, deletedCommentsInput{Project: "a/b"})
	if err != nil || seen != "GET /api/v1/projects/a/b/trash?limit=30" {
		t.Fatalf("%v %q", err, seen)
	}
	for _, want := range []string{"- cambio @7 · lo borró ana el 2026-12-01 · se elimina desde el 2026-12-31 · c1", "- wiki inicio · lo borró beto el 2026-12-02 · c2", "cursor=xx"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en:\n%s", want, got)
		}
	}
}

func TestLaunchRecurringIssueDiceElIssue(t *testing.T) {
	var seen string
	const id = "00000000-0000-0000-0000-000000000001"
	ctx, s := codeSession(http.StatusCreated, `{"number":9,"url":"https://x/a/b/issues/9"}`, &seen)
	got, err := s.launchRecurringIssue(ctx, launchRecurringIssueIn{Project: "a/b", ID: id})
	if err != nil || seen != "POST /api/v1/projects/a/b/recurring-issues/"+id+"/launch" || !strings.Contains(got, "a/b#9") {
		t.Errorf("%v %q %q", err, seen, got)
	}
}

func TestOpenDiscussionMandaLasOpcionesDeLaEncuesta(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusCreated, `{"number":4,"url":"https://x/a/b/discussions/4"}`, &seen)
	_, err := s.openDiscussion(ctx, discussionOpenInput{Project: "a/b", Category: "encuestas", Title: "t", Body: "x", PollOptions: []string{"sí", "no"}})
	if err != nil || seen != `POST /api/v1/projects/a/b/discussions {"body":"x","category":"encuestas","poll_options":["sí","no"],"title":"t"}` {
		t.Errorf("%v %q", err, seen)
	}
}

func TestRecurringIssueMandaLaColaYElPlan(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusCreated, `{"id":"r1","enabled":true,"queue":true,"priority":"alta","needs":["go"]}`, &seen)
	got, err := s.createRecurringIssue(ctx, createRecurringIssueIn{Project: "a/b", Title: "t", Every: "day", Queue: true, Priority: "alta",
		Needs: []string{"go"}, Folders: []string{"docs"}, Size: "grande", Level: "medio", Plan: []planTaskInput{{ID: "a", Title: "x"}}})
	if err != nil || !strings.Contains(got, "prioridad alta") || !strings.Contains(got, "pide saber: go") {
		t.Fatalf("%v %q", err, got)
	}
	for _, want := range []string{`"queue":true`, `"priority":"alta"`, `"needs":["go"]`, `"folders":["docs"]`, `"size":"grande"`, `"level":"medio"`,
		`"plan":[{"id":"a","title":"x"}]`} {
		if !strings.Contains(seen, want) {
			t.Errorf("falta %s en %s", want, seen)
		}
	}
	off, empty := false, ""
	changes := setRecurringIssueIn{Queue: &off, Priority: &empty, Plan: []planTaskInput{}}.changes()
	if len(changes) != 3 {
		t.Errorf("solo lo dicho: %v", changes)
	}
}
