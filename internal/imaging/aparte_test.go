package imaging

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

var extra = Limits{MaxSide: 16384, MaxPixels: 30_000_000, Output: 400 * 400, WebPGIF: true}

// Las imágenes de prueba de WebP que publica su documentación: un píxel con pérdida, uno sin pérdida y una animación.
const (
	webpLossy    = "UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA"
	webpLossless = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="
	webpAnimated = "UklGRlIAAABXRUJQVlA4WAoAAAASAAAAAAAAAAAAQU5JTQYAAAD/////AABBTk1GJgAAAAAAAAAAAAAAAAAAAGQAAABWUDhMDQAAAC8AAAAQBxAREYiI/gcA"
)

func unbase(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestOpenWebP(t *testing.T) {
	for name, data := range map[string]string{"con pérdida": webpLossy, "sin pérdida": webpLossless} {
		m, err := Open(context.Background(), unbase(t, data), extra)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if w, h := m.Size(); w != 1 || h != 1 {
			t.Errorf("%s: %d×%d", name, w, h)
		}
		m.Close()
	}
	if _, err := Open(context.Background(), unbase(t, webpAnimated), extra); !errors.Is(err, ErrAnimated) {
		t.Errorf("animado: %v", err)
	}
	cut := unbase(t, webpLossy)
	if _, err := Open(context.Background(), cut[:32], extra); !errors.Is(err, ErrBroken) {
		t.Errorf("cortado: %v", err)
	}
}

func TestOpenGIFSoloElPrimerFotograma(t *testing.T) {
	first := image.NewPaletted(image.Rect(10, 10, 20, 20), color.Palette{color.RGBA{255, 0, 0, 255}})
	second := image.NewPaletted(image.Rect(0, 0, 40, 30), color.Palette{color.RGBA{0, 0, 255, 255}})
	var b bytes.Buffer
	err := gif.EncodeAll(&b, &gif.GIF{Image: []*image.Paletted{first, second}, Delay: []int{10, 10}, Config: image.Config{Width: 40, Height: 30}})
	if err != nil {
		t.Fatal(err)
	}
	m, err := Open(context.Background(), b.Bytes(), extra)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if w, h := m.Size(); w != 40 || h != 30 {
		t.Fatalf("%d×%d", w, h)
	}
	out := m.Render(image.Rectangle{}, 40, 30, false)
	if inside, outside := out.RGBAAt(15, 15), out.RGBAAt(2, 2); inside != (color.RGBA{255, 0, 0, 255}) || outside.A != 0 {
		t.Errorf("dentro %v, fuera %v", inside, outside)
	}
}

// Lo que vuelve del proceso aparte viene reducido; el tamaño y los recortes siguen siendo los de la imagen subida.
func TestOpenReducidaConservaLasMedidas(t *testing.T) {
	src := image.NewPaletted(image.Rect(0, 0, 3000, 2000), color.Palette{color.Black, color.White})
	for y := range 2000 {
		for x := 1500; x < 3000; x++ {
			src.SetColorIndex(x, y, 1)
		}
	}
	var b bytes.Buffer
	if err := gif.Encode(&b, src, nil); err != nil {
		t.Fatal(err)
	}
	m, err := Open(context.Background(), b.Bytes(), extra)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if w, h := m.Size(); w != 3000 || h != 2000 {
		t.Fatalf("%d×%d", w, h)
	}
	if got := m.src.Bounds(); got.Dx()*got.Dy() > childOutPixels {
		t.Errorf("sin reducir: %v", got)
	}
	right := m.Render(image.Rect(2900, 1900, 3000, 2000), 10, 10, false)
	if c := right.RGBAAt(5, 5); c.R != 255 {
		t.Errorf("recorte de la derecha: %v", c)
	}
}

func TestInspectLimitaWebPYGIF(t *testing.T) {
	if _, err := Inspect([]byte("GIF89a\x88\x13\xa0\x0f"), extra); !errors.Is(err, ErrHeavy) { // 5000×4000
		t.Errorf("GIF de 20 MP: %v", err)
	}
	vp8l := []byte("RIFF\x00\x00\x00\x00WEBPVP8L\x05\x00\x00\x00\x2f\x00\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.LittleEndian.PutUint32(vp8l[21:], 2999|2999<<14) // 3000×3000
	if _, err := Inspect(vp8l, extra); !errors.Is(err, ErrHeavy) {
		t.Errorf("WebP sin pérdida de 9 MP: %v", err)
	}
}

func TestWebPInfoLeeLaOrientacion(t *testing.T) {
	tiff := "MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x06\x00\x00\x00\x00\x00\x00"
	data := "RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x08\x00\x00\x00\x00\x00\x00\x00\x00\x00" + "EXIF\x1a\x00\x00\x00" + tiff
	if got := webpInfo([]byte(data)); got.orientation != 6 || got.animated || got.heavy {
		t.Errorf("%+v", got)
	}
}

// Los planos de un WebP con pérdida van de 16 a 235.
func TestVideoRange(t *testing.T) {
	for y, want := range map[uint8]uint16{16: 0, 235: 0xffff} {
		img := image.NewYCbCr(image.Rect(0, 0, 1, 1), image.YCbCrSubsampleRatio420)
		img.Y[0], img.Cb[0], img.Cr[0] = y, 128, 128
		if c := (videoRange{YCbCr: img}).RGBA64At(0, 0); c.R != want || c.G != want || c.B != want || c.A != 0xffff {
			t.Errorf("Y=%d: %v", y, c)
		}
	}
}

// El recorte se pide sobre la imagen enderezada y en memoria hay otra, reducida y sin enderezar.
func TestRecorteDeUnaImagenReducidaYGirada(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 10 {
		for x := range 20 {
			src.SetRGBA(x, y, color.RGBA{R: 255, A: 255}) // arriba a la izquierda, tal como está guardada
		}
	}
	m := &Image{src: src, w: 400, h: 200, o: 6, release: func() {}}
	if w, h := m.Size(); w != 200 || h != 400 {
		t.Fatalf("tamaño %d×%d", w, h)
	}
	// Con orientación 6, lo de arriba a la izquierda se ve arriba a la derecha.
	if c := m.Render(image.Rect(100, 0, 200, 200), 10, 20, false).RGBAAt(5, 10); c.R != 255 {
		t.Errorf("arriba a la derecha: %v", c)
	}
	if c := m.Render(image.Rect(0, 200, 100, 400), 10, 20, false).RGBAAt(5, 10); c.A != 0 {
		t.Errorf("abajo a la izquierda: %v", c)
	}
}
