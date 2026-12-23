package web

import (
	"jighub/internal/web/vistas/vbase"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Toda «Ayuda de esta pantalla» lleva a una página y a un apartado que existen.
func TestAyudaDeEstaPantalla(t *testing.T) {
	h := helpDocs()
	for screen, href := range vbase.ScreenHelpHref {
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
	entries, err := filepath.Glob("vistas/*/*.templ")
	if err != nil {
		t.Fatal(err)
	}
	use := regexp.MustCompile(`@screenHelp\("([^"]+)"\)`)
	for _, e := range entries {
		b, err := os.ReadFile(e)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range use.FindAllStringSubmatch(string(b), -1) {
			if vbase.ScreenHelpHref[m[1]] == "" {
				t.Errorf("%s: la pantalla %q no está en screenHelpHref", e, m[1])
			}
		}
	}
}
