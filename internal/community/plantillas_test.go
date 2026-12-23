package community

import (
	"strings"
	"testing"
)

func TestTextosDePartida(t *testing.T) {
	for key := range starterKeys {
		text, ok := StarterText(key, "jig")
		if !ok || text == "" || strings.Contains(text, "{{") {
			t.Errorf("%s: %v %q", key, ok, text)
		}
		if key != WelcomeKey && StandardPath(key) == "" {
			t.Errorf("%s no tiene ruta", key)
		}
	}
	for _, key := range []string{"", "licencia", "../x", "temas"} {
		if _, ok := StarterText(key, "jig"); ok {
			t.Errorf("%q no debería tener texto", key)
		}
	}
}

func TestElLeameTieneTextoDePartida(t *testing.T) {
	text, ok := StarterText("readme", "jig")
	if !ok || !strings.HasPrefix(text, "# jig\n") || StandardPath("readme") != "README.md" {
		t.Fatalf("%v %q", ok, text)
	}
}
