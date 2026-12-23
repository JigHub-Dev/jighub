package web

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// Toda «Ayuda de esta pantalla» lleva a una página y a un apartado que existen.
func TestAyudaDeEstaPantalla(t *testing.T) {
	h := helpDocs()
	for screen, href := range screenHelpHref {
		slug, anchor, _ := strings.Cut(strings.TrimPrefix(href, "/ayuda/"), "#")
		p, ok := h.Page(slug)
		if !ok {
			t.Errorf("%s: no hay página de ayuda %q", screen, slug)
			continue
		}
		if anchor != "" && !strings.Contains(p.HTML, `id="`+anchor+`"`) {
			t.Errorf("%s: %q no tiene el apartado %q", screen, slug, anchor)
		}
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	use := regexp.MustCompile(`@screenHelp\("([^"]+)"\)`)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".templ") {
			continue
		}
		b, err := os.ReadFile(e.Name())
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range use.FindAllStringSubmatch(string(b), -1) {
			if screenHelpHref[m[1]] == "" {
				t.Errorf("%s: la pantalla %q no está en screenHelpHref", e.Name(), m[1])
			}
		}
	}
}
