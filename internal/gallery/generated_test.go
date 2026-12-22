package gallery

import (
	"encoding/xml"
	"io"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestGeneratedDeterministaValidaYVariada(t *testing.T) {
	nFamilies := len(families)
	families, colors, seen := map[int]bool{}, map[int]bool{}, map[string]bool{}
	for i := range 200 {
		id := uuid.NewSHA1(uuid.Nil, []byte{byte(i)})
		svg := Generated(id)
		if svg != Generated(id) {
			t.Fatal("la misma identidad dio dos portadas")
		}
		seen[svg] = true
		f, p, _ := recipe(id)
		families[f], colors[p] = true, true
		for _, bad := range []string{"style", "<text", " id=", "Gradient", "<script", "href", "url(", "NaN"} {
			if strings.Contains(svg, bad) {
				t.Fatalf("familia %d: la portada lleva %q, que la CSP o las reglas no admiten: %s", f, bad, svg)
			}
		}
		if !strings.HasPrefix(svg, `<svg class="portada-gen" viewBox="0 0 640 400"`) {
			t.Fatalf("cabecera: %.80s", svg)
		}
		if len(svg) > 8<<10 {
			t.Errorf("familia %d: %d bytes; va dentro de la página", f, len(svg))
		}
		d := xml.NewDecoder(strings.NewReader(svg))
		for {
			if _, err := d.Token(); err == io.EOF {
				break
			} else if err != nil {
				t.Fatalf("familia %d: SVG roto: %v", f, err)
			}
		}
	}
	if len(families) != nFamilies || len(colors) != len(palettes) {
		t.Errorf("en 200 portadas salieron %d composiciones y %d paletas", len(families), len(colors))
	}
	if len(seen) != 200 {
		t.Errorf("solo %d portadas distintas de 200", len(seen))
	}
}
