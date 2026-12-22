package pathwatch

import (
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{"/src/web/": "src/web", " docs/API.md ": "docs/API.md", "a..b": "a..b"} {
		if got, err := Clean(in); err != nil || got != want {
			t.Errorf("%q: %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "/", "..", "../a", "a/../b", "a//b", "a\nb", ".", strings.Repeat("a", MaxPath+1)} {
		if got, err := Clean(in); err == nil {
			t.Errorf("%q debía fallar y dio %q", in, got)
		}
	}
}

func TestNotice(t *testing.T) {
	title, href := Notice("equipo/jig", "internal/web", 1, 7)
	if title != "Cambió «internal/web» en equipo/jig (@7)" || href != "/equipo/jig/cambio/7" {
		t.Errorf("uno: %q %q", title, href)
	}
	title, href = Notice("equipo/jig", "a b/c#", 3, 9)
	if !strings.Contains(title, "3 cambios, el último @9") || href != "/equipo/jig/historia/a%20b/c%23" {
		t.Errorf("varios: %q %q", title, href)
	}
}
