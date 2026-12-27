package issueimport

import (
	"strings"
	"testing"
	"time"
)

// Lo que solo GitLab entiende llega como markdown corriente; el código no se toca.
func TestGitLabTextsReadOutsideGitLab(t *testing.T) {
	p := GitLabProject{Server: "https://gitlab.example", Path: "g/p"}
	secret := strings.Repeat("ab", 16)
	got := p.Links("![a](/uploads/" + secret + "/a(1).png){width=600 height=300} :slight_smile: :thumbsup_tone3:\n" +
		">>>\ncitado\n\notra\n>>>\n`x:slight_smile:`\n```\n>>>\n![b](c){width=1}\n```")
	want := "![a](https://gitlab.example/g/p/uploads/" + secret + "/a(1).png) :slightly_smiling_face: :thumbsup:\n" +
		"\n> citado\n>\n> otra\n\n`x:slight_smile:`\n```\n>>>\n![b](c){width=1}\n```"
	if got != want {
		t.Fatalf("texto:\n%q\nqueda\n%q", got, want)
	}
}

// Las direcciones a notas y a «work items» del mismo proyecto llevan a lo de aquí.
func TestGitLabOwnURLs(t *testing.T) {
	g := NewGitLab("", GitLabProject{Server: "https://gitlab.example", Path: "g/p"})
	var seen []issueRef
	body, n := rewriteURLs("https://gitlab.example/g/p/-/issues/5#note_77 https://gitlab.example/g/p/-/work_items/6 https://gitlab.example/g/p/issues/7",
		ownURLRE(g.Origin()), func(r issueRef) (string, string, bool) {
			seen = append(seen, r)
			return "#1", "/x", true
		})
	if n != 3 || body != "[#1 (comentario)](/x) #1 #1" || seen[0] != (issueRef{number: 5, comment: 77}) {
		t.Fatalf("direcciones: %d %q %+v", n, body, seen)
	}
}

// Un hito cerrado en GitLab no queda cerrado a la hora de importarlo.
func TestGitLabClosedMilestoneKeepsADate(t *testing.T) {
	g := NewGitLab("", GitLabProject{Server: "https://gitlab.example", Path: "g/p"})
	at := time.Date(2020, 5, 1, 0, 0, 0, 0, time.UTC)
	got := g.neutral(glIssue{Milestone: &glMilestone{Title: "v1", State: "closed", UpdatedAt: at}}).Milestone
	if got.ClosedAt == nil || !got.ClosedAt.Equal(at) {
		t.Fatalf("cierre del hito: %+v", got)
	}
}
