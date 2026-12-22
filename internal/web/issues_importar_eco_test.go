package web

import "testing"

func TestImportEchoDropsCredentials(t *testing.T) {
	for _, v := range []string{"https://oauth2:glpat-abc@gitlab.com/g/p", "https://ghp_abc@github.com/o/r", "ghp_abc", "https://gitlab.com/g/p/-/issues?private_token=abc"} {
		if got := importEcho(v); got != "" {
			t.Errorf("%q vuelve en la dirección: %q", v, got)
		}
	}
	for _, v := range []string{"golang/go", "gitlab.com/grupo/sub/proyecto", "https://gitlab.com/g/p/-/issues?state=opened"} {
		if got := importEcho(v); got != v {
			t.Errorf("%q no se conserva: %q", v, got)
		}
	}
}
