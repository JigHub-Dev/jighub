package web

import (
	"bytes"
	"context"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
)

func pngDe(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestImagenQueSeCargaYLaQueNo(t *testing.T) {
	enorme := pngDe(t, 1, 1)
	// La cabecera de un PNG que dice 50 000 × 50 000 sin serlo: bastan sus medidas para no cargarlo.
	binary.BigEndian.PutUint32(enorme[16:20], 50000)
	binary.BigEndian.PutUint32(enorme[20:24], 50000)
	binary.BigEndian.PutUint32(enorme[29:33], crc32.ChecksumIEEE(enorme[12:29])) // Go comprueba la suma del IHDR
	for _, c := range []struct {
		name, path string
		head       []byte
		size       int64
		shown      bool
		w          int
		note       string
	}{
		{"png", "a.PNG", pngDe(t, 40, 30), 100, true, 40, ""},
		{"svg", "a.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 12"></svg>`), 70, true, 24, ""},
		{"avif sin medidas", "a.avif", []byte("\x00\x00\x00\x1cftypavif...."), 100, true, 0, ""},
		{"texto con extensión de imagen", "a.png", []byte("hola"), 4, false, 0, "no es una imagen"},
		{"html con extensión svg", "a.svg", []byte(`<html><script>x</script></html>`), 31, false, 0, "no es una imagen"},
		{"otra extensión", "a.txt", pngDe(t, 1, 1), 70, false, 0, "no es una imagen"},
		{"pesa demasiado", "a.png", pngDe(t, 1, 1), vbase.MaxImageBytes + 1, false, 0, "pasa del tope"},
		{"demasiados píxeles", "a.png", enorme, 100, false, 50000, "demasiado grande"},
	} {
		side := describeImage(context.Background(), c.path, c.head, jigd.CatInfo{Size: c.size})
		if side.shown != c.shown || side.Width != c.w || !strings.Contains(side.Note, c.note) || (c.shown && side.Note != "") {
			t.Errorf("%s: shown=%v w=%d note=%q", c.name, side.shown, side.Width, side.Note)
		}
	}
}

func TestDiffJSONMarcaLasImagenes(t *testing.T) {
	var b bytes.Buffer
	if err := diffJSON(&b, jigd.Diff{Files: []jigd.FileDiff{{Path: "docs/Captura.PNG", Op: "modify", Binary: true}, {Path: "a.go", Op: "modify"}}}); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); strings.Count(got, `"image":true`) != 1 {
		t.Errorf("solo la imagen va marcada: %s", got)
	}
}
