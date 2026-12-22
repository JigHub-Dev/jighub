package issueimport

import (
	"strings"
	"testing"
)

// Una dirección o un nombre que da el origen no pueden salirse de su enlace: fuera de él una mención ya no iría neutralizada.
func TestOriginLinksCannotBreakOut(t *testing.T) {
	o := NewGitLab("", GitLabProject{Server: "https://gitlab.example", Path: "acme/app"}).Origin()
	for _, bad := range []string{"https://x.example/) @ana (", "https://x.example/\n\n@ana", "javascript:alert%281%29", "https://x.example/a b"} {
		body, err := IssueBody(o, Issue{Number: 3, Body: "hola", URL: bad, Author: "octo\n\n@ana"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(body, bad) || !strings.Contains(body, "(https://gitlab.example/acme/app/-/issues/3)") || strings.Contains(body, "octo\n") {
			t.Errorf("con %q: %q", bad, body)
		}
		text, err := CommentBody(o, Comment{Body: "hola", URL: bad})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(text, "ver el original") {
			t.Errorf("con %q: %q", bad, text)
		}
	}
	good := "https://gitlab.example/acme/app/-/issues/3#note_9"
	if text, err := CommentBody(o, Comment{Body: "hola", URL: good}); err != nil || !strings.Contains(text, "("+good+")") {
		t.Errorf("una dirección buena se perdió: %q, %v", text, err)
	}
}
