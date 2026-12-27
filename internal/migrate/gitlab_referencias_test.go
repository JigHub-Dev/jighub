package migrate

import "testing"

// En GitLab, «!N» y la dirección de un merge request o de un issue del mismo proyecto apuntan a lo de aquí.
func TestGitLabMergeRequestReferences(t *testing.T) {
	to := func(n int) (string, bool) {
		return map[int]string{-4: "@7", -5: "#3", 2: "#9"}[n], n == -4 || n == -5 || n == 2
	}
	link := "https://gitlab.example/g/p/-/"
	got, links := rewriteLinks("ver https://gitlab.example/G/P/-/merge_requests/4 y https://gitlab.example/g/p/-/issues/2", link, to)
	got, refs := rewriteMergeRefs(got+" (!5) g/o!4 a!=4 !8 `!4` ![x](y)", to)
	want := "ver @7 y #9 (#3) g/o!4 a!=4 !8 `!4` ![x](y)"
	if got != want || links != 2 || refs != 1 {
		t.Fatalf("%d %d %q", links, refs, got)
	}
}

// En Gitea la dirección de un pull request lleva «pulls».
func TestGiteaPullRequestURL(t *testing.T) {
	got, n := rewriteLinks("ver https://git.example/o/r/pulls/4.", "https://git.example/o/r/", func(int) (string, bool) { return "@7", true })
	if n != 1 || got != "ver @7." {
		t.Fatalf("%d %q", n, got)
	}
}
