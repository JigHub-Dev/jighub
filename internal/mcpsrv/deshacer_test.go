package mcpsrv

import (
	"strings"
	"testing"
)

// Lo creado por MCP dice cómo quitarlo, con el identificador que hace falta.
func TestLoCreadoDiceComoDeshacerlo(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"POST /api/v1/projects/a/b/issues":                    `{"number":7,"url":"https://x/7"}`,
		"POST /api/v1/projects/a/b/changes/3/review-requests": `{"review_requests":[{"id":"sol-1","reviewer":"ana"}]}`,
		"POST /api/v1/projects/a/b/releases":                  `{"tag":"v1","state":"draft","tx":3,"url":"https://x/v1"}`,
		"POST /api/v1/projects/a/b/issues/7/comments":         `{"id":"com-1","url":"https://x/7#c"}`,
	}, &seen)
	check := func(out string, err error, want string) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en:\n%s", want, out)
		}
	}
	out, err := s.openIssue(ctx, openIssueInput{Project: "a/b", Title: "t"})
	check(out, err, "update_issue con number=7 y state=closed")
	out, err = s.comment(ctx, commentInput{Project: "a/b", Issue: 7, Body: "x"})
	check(out, err, "delete_comment lo borra")
	out, err = s.requestReview(ctx, requestReviewInput{Project: "a/b", Change: 3, Reviewer: "@ana"})
	check(out, err, "withdraw_review_request con request_id=sol-1")
	out, err = s.createRelease(ctx, releaseCreateInput{Project: "a/b", Tag: "v1"})
	check(out, err, "update_release con tag=v1 y delete=true")
}
