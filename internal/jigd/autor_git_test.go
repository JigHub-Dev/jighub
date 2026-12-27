package jigd

import "testing"

func TestGitAuthor(t *testing.T) {
	sha := "7fd74f9"
	r := Record{Kind: Kind{Type: "land"}, Task: UploadTask, OriginCommit: &sha, Claimed: &Claimed{Author: "Carla <carla@example.test>"}}
	if n, e := r.GitAuthor(); n != "Carla" || e != "carla@example.test" {
		t.Errorf("subido desde git: %q %q", n, e)
	}
	r.Kind.Type = "import" // el @1 de una historia subida a un proyecto nuevo
	if n, _ := r.GitAuthor(); n != "Carla" || !r.Uploaded() {
		t.Errorf("primer cambio subido desde git: %q %v", n, r.Uploaded())
	}
	r.OriginCommit = nil // un land cualquiera puede decir lo que quiera
	if n, e := r.GitAuthor(); n != "" || e != "" {
		t.Errorf("land normal: %q %q", n, e)
	}
}
