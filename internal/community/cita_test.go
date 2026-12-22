package community_test

import (
	"strings"
	"testing"

	"jighub/internal/community"
)

func TestCitaDeUnCitationCff(t *testing.T) {
	c, err := community.ParseCitation([]byte("cff-version: 1.2.0\ntitle: Herramientas & más\nversion: 1.0\ndate-released: 2026-12-01\ndoi: 10.1/x_y\nauthors:\n  - family-names: Pérez\n    given-names: Ana\n  - name: \"Equipo {jig}\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Pérez, A., Equipo {jig} (2026). Herramientas & más (versión 1.0). https://doi.org/10.1/x_y"; c.Text() != want {
		t.Fatalf("texto: %q", c.Text())
	}
	bib := c.BibTeX()
	for _, want := range []string{"@software{prez2026,", "author = {Pérez, Ana and {Equipo jig}},", `title = {Herramientas \& más},`, "doi = {10.1/x_y},"} {
		if !strings.Contains(bib, want) {
			t.Fatalf("falta %q en:\n%s", want, bib)
		}
	}
	for _, bad := range []string{"", "title: sin autores", "authors: [{name: x}]", "title: [", strings.Repeat("a", community.CitationMaxBytes+1)} {
		if _, err := community.ParseCitation([]byte(bad)); err == nil {
			t.Fatalf("no se debe poder citar: %.40q", bad)
		}
	}
}
