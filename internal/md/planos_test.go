package md

import (
	"strings"
	"testing"
)

func TestBloquesDibujados(t *testing.T) {
	geo := "```geojson\n{\"type\":\"Feature\",\"properties\":{\"name\":\"<b>x</b>\"},\"geometry\":{\"type\":\"LineString\",\"coordinates\":[[0,0],[1,1]]}}\n```\n"
	out, err := RenderRich([]byte(geo), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<figure class="md-plano"><svg viewBox="0 0 `, `class="geo-linea"`, "&lt;b&gt;x&lt;/b&gt;", "ver el texto"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if strings.Contains(out, "<b>") || strings.Count(out, "</code></pre>") != 1 {
		t.Errorf("sin HTML del texto y sin cierres de más: %s", out)
	}
	stl := "```stl\nsolid a\nfacet\nouter loop\nvertex 0 0 0\nvertex 1 0 0\nvertex 0 1 1\nendloop\nendfacet\nendsolid\n```\n"
	if out, _ = RenderRich([]byte(stl), nil); !strings.Contains(out, `class="pieza-t`) {
		t.Errorf("stl: %s", out)
	}
	if out, _ = RenderRich([]byte("```geojson\nno es\n```\n"), nil); strings.Contains(out, "<svg") || !strings.Contains(out, "no es") {
		t.Errorf("lo que no se lee sale como código: %s", out)
	}
	if out, _ = RenderRich([]byte(strings.Repeat(geo+"\n", 6)), nil); strings.Count(out, "<svg") != maxPlans {
		t.Errorf("tope por documento: %d", strings.Count(out, "<svg"))
	}
}
