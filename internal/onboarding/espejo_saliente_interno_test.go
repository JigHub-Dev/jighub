package onboarding

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestDeclaresPrivatePaths(t *testing.T) {
	for toml, want := range map[string]bool{
		"":                                        false,
		"[commands]\ntest = \"true\"\n":           false,
		"[export]\nprivate = []\n":                false,
		"[export]\nprivate = [\"secreto/\"]\n":    true,
		"[export]\nprivate = [\n  \"a\",\n]\n":    true,
		"export.private = [\"secreto/\"]\n":       true,
		"export = { private = [\"secreto/\"] }\n": true,
		"[ \"export\" ]\n\"private\" = [\"x\"]\n": true,
	} {
		if got := declaresPrivatePaths([]byte(toml)); got != want {
			t.Errorf("%q: %v", toml, got)
		}
	}
}

func TestClassifyPushStopsWhenTheDestinationDiverged(t *testing.T) {
	u := &url.URL{Scheme: "https", Host: "github.com"}
	for out, want := range map[string]string{
		"!\tabc:refs/heads/main\t[rejected] (fetch first)":                                            PushDiverged,
		"!\tabc:refs/heads/main\t[rejected] (non-fast-forward)":                                       PushDiverged,
		"!\tabc:refs/heads/main\t[remote rejected] (protected branch hook declined)":                  PushRefused,
		"remote: Permission to a/b.git denied to x.\nfatal: The requested URL returned error: 403":    CodeAuth,
		"ERROR: The key you are authenticating with has been marked as read only.":                    CodeAuth,
		"fatal: repository 'https://github.com/a/b.git/' not found\nreturned error: 404 en el camino": CodeNotFound,
	} {
		if f := classifyPush(out, u); f.Code != want || !f.Permanent {
			t.Errorf("%q: %s (permanente %v)", out, f.Code, f.Permanent)
		}
	}
	if f := classifyPush("fatal: unable to access: Could not resolve host: github.com", u); f.Permanent {
		t.Error("un fallo de red se reintenta")
	}
}

func TestExportRulesBlockThePush(t *testing.T) {
	home := t.TempDir()
	mirror := filepath.Join(home, "git-mirror", "demo.git")
	if ruled, err := hasExportRules(mirror, "demo"); ruled || err != nil {
		t.Fatal(ruled, err)
	}
	dir := filepath.Join(home, "export-scan")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for text, want := range map[string]bool{"# solo un comentario\n\n": false, "# regla\nsecreto\n": true} {
		if err := os.WriteFile(filepath.Join(dir, "demo.txt"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if ruled, err := hasExportRules(mirror, "demo"); ruled != want || err != nil {
			t.Errorf("%q: %v %v", text, ruled, err)
		}
	}
}
