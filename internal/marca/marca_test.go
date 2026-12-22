package marca

import (
	"bytes"
	"image/png"
	"math"
	"regexp"
	"strings"
	"testing"
)

func TestIconos(t *testing.T) {
	for name, size := range map[string]int{"icono-192.png": 192, "icono-512.png": 512, "icono-maskable-512.png": 512, "apple-touch-icon.png": 180} {
		img, err := png.Decode(bytes.NewReader(Files()[name]))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if img.Bounds().Dx() != size || img.Bounds().Dy() != size {
			t.Errorf("%s mide %v", name, img.Bounds())
		}
		// En el maskable nada del dibujo sale del círculo seguro.
		if name != "icono-maskable-512.png" {
			continue
		}
		for y := range size {
			for x := range size {
				if r, _, _, _ := img.At(x, y).RGBA(); r>>8 > 0x40 && math.Hypot(float64(x-size/2), float64(y-size/2)) > 0.4*float64(size) {
					t.Fatalf("%s: dibujo fuera del margen seguro en %d,%d", name, x, y)
				}
			}
		}
	}
}

func TestNombreAccesible(t *testing.T) {
	if got := Logo.SVG("l", 23, "jighub"); !strings.Contains(got, `role="img" aria-label="jighub"`) || !strings.Contains(got, `width="77.4" height="23"`) {
		t.Errorf("con nombre: %s", got)
	}
	if got := MascotaBienvenida.SVG("l", 20, ""); !strings.Contains(got, `aria-hidden="true"`) || strings.Contains(got, "aria-label") {
		t.Errorf("decorativo: %s", got)
	}
}

// Los dibujos conviven en una página: ningún id se repite. Los que se rasterizan se leen enteros.
func TestDibujos(t *testing.T) {
	seen := map[string]bool{}
	for _, d := range []Drawing{Logo, Simbolo, Simbolo16, Mascota404, MascotaBienvenida} {
		for _, m := range regexp.MustCompile(` id="([^"]+)"`).FindAllStringSubmatch(d.inner, -1) {
			if seen[m[1]] {
				t.Errorf("id repetido: %s", m[1])
			}
			seen[m[1]] = true
		}
	}
	for _, d := range []Drawing{Logo, Simbolo, Simbolo16} {
		if len(d.layers()) == 0 {
			t.Error("dibujo vacío")
		}
	}
}
