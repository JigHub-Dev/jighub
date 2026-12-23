package community

import (
	"strings"
	"testing"
)

func TestInsigniasYFeedsDeUnProyecto(t *testing.T) {
	s := ReadmeShields("https://j.test/a/b", "x](mala) [y", true)
	if len(s) != 3 || s[2].Image != "https://j.test/a/b/insignia/tareas.svg" || s[1].Link != "https://j.test/a/b/versiones/ultima" {
		t.Fatalf("insignias: %+v", s)
	}
	if strings.Count(s[0].Markdown, "](") != 2 {
		t.Errorf("un nombre no puede cambiar el enlace: %s", s[0].Markdown)
	}
	if len(ReadmeShields("b", "n", false)) != 2 {
		t.Error("sin issues no hay insignia de tareas")
	}
	for _, f := range ProjectFeeds("b", false, false, false) {
		if f.Key == "wiki" || f.Key == "discusiones" || strings.HasPrefix(f.Key, "para-") {
			t.Errorf("una sección apagada no tiene feed: %s", f.Key)
		}
	}
}
