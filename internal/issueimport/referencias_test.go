package issueimport

import "testing"

func TestReferencesBetweenImportedIssuesLinkAgain(t *testing.T) {
	to := func(n int) (string, bool) {
		here, ok := map[int]string{12: "#3", 40: "@41"}[n]
		return here, ok
	}
	for _, c := range []struct{ in, want string }{
		{`Ver \#12 y (\#40), no \#99.`, `Ver #3 y (@41), no \#99.`},
		{`\#12`, `#3`},
		{`otro/repo\#12 y C\#12 y \\#12 y \#12a`, `otro/repo\#12 y C\#12 y \\#12 y \#12a`},
		{"`\\#12` y \\#12\n```\n\\#12\n```\n    \\#12", "`\\#12` y #3\n```\n\\#12\n```\n    \\#12"},
	} {
		if got, _ := RewriteRefs(c.in, to); got != c.want {
			t.Errorf("%q -> %q, quería %q", c.in, got, c.want)
		}
	}
}
