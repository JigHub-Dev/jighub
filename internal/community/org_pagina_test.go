package community_test

import (
	"testing"

	"jighub/internal/community"
)

// La marca de verificada sale solo si el sitio publicado está en un dominio verificado.
func TestCoveringDomain(t *testing.T) {
	domains := []string{"example.org", "example.net"}
	for site, want := range map[string]string{
		"https://example.org/":        "example.org",
		"https://Docs.Example.org/a":  "example.org",
		"https://example.net:8443/":   "example.net",
		"https://malexample.org/":     "",
		"https://example.org.otro.io": "",
		"https://otro.io/example.org": "",
		"":                            "",
	} {
		if got := community.CoveringDomain(site, domains); got != want {
			t.Errorf("%q: %q, quería %q", site, got, want)
		}
	}
}
