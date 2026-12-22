package imaging

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"jighub/internal/tope"
)

var all = Limits{MaxSide: 16384, MaxPixels: 30_000_000, Output: 400 * 400}

// jpegHeader es un JPEG que solo declara su tamaño y sus componentes: basta para lo que se mira antes de decodificar.
func jpegHeader(marker byte, w, h uint16, sampling ...byte) []byte {
	seg := []byte{8}
	seg = binary.BigEndian.AppendUint16(seg, h)
	seg = binary.BigEndian.AppendUint16(seg, w)
	seg = append(seg, byte(len(sampling)))
	for i, s := range sampling {
		seg = append(seg, byte(i+1), s, 0)
	}
	out := append([]byte{0xff, 0xd8, 0xff, marker}, binary.BigEndian.AppendUint16(nil, uint16(len(seg)+2))...)
	return append(append(out, seg...), 0xff, 0xda, 0, 2) // empiezan los datos: aquí para DecodeConfig
}

func TestInspectCalculaElCosteAntesDeDecodificar(t *testing.T) {
	cost := func(data []byte) int64 {
		t.Helper()
		h, err := Inspect(data, all)
		if err != nil {
			t.Fatal(err)
		}
		return h.Cost
	}
	movil := cost(jpegHeader(0xc0, 4000, 3000, 0x22, 0x11, 0x11))
	if movil < 18_000_000 || movil > 24<<20 {
		t.Errorf("una foto de móvil de 12 MP cuesta %d MB", movil>>20)
	}
	if progresiva := cost(jpegHeader(0xc2, 4000, 3000, 0x22, 0x11, 0x11)); progresiva < movil+4*18_000_000 {
		t.Errorf("progresiva: %d MB, quiero además los coeficientes", progresiva>>20)
	}
	grande := jpegHeader(0xc2, 5000, 4000, 0x11, 0x11, 0x11)
	if cost(grande) <= MaxCost {
		t.Errorf("20 MP progresiva sin submuestreo cabe: %d MB", cost(grande)>>20)
	}
	if _, err := Open(context.Background(), grande, all); !errors.Is(err, ErrPixels) {
		t.Errorf("20 MP progresiva: %v", err)
	}
}

func TestInspectRechaza(t *testing.T) {
	var deep bytes.Buffer
	if err := png.Encode(&deep, image.NewRGBA64(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"CMYK":          {jpegHeader(0xc2, 100, 100, 0x11, 0x11, 0x11, 0x11), ErrCMYK},
		"16 bits":       {deep.Bytes(), ErrDepth},
		"no es imagen":  {[]byte("<svg/>"), ErrFormat},
		"lado excesivo": {jpegHeader(0xc0, 20000, 1, 0x11), ErrPixels},
	} {
		if _, err := Inspect(c.data, all); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, quiero %v", name, err, c.want)
		}
	}
}

func TestRenderReduceYEndereza(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 301, 200))
	for y := range 200 {
		for x := range 301 {
			c := color.RGBA{0, 0, 255, 255}
			if x < 150 {
				c = color.RGBA{255, 0, 0, 255}
			}
			src.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, src, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	m, err := Open(context.Background(), b.Bytes(), all)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	m.o = 6 // de lado: lo que estaba a la izquierda queda arriba
	if w, h := m.Size(); w != 200 || h != 301 {
		t.Fatalf("tamaño enderezado %d×%d", w, h)
	}
	out := m.Render(image.Rect(0, 0, 200, 301), 40, 60, false)
	top, bottom := out.RGBAAt(20, 5), out.RGBAAt(20, 55)
	if out.Bounds().Dx() != 40 || out.Bounds().Dy() != 60 || top.R < 200 || top.B > 60 || bottom.B < 200 || bottom.R > 60 {
		t.Fatalf("%v: arriba %v, abajo %v", out.Bounds(), top, bottom)
	}
	clear := image.NewRGBA(image.Rect(0, 0, 4, 4))
	if got := reduce(clear, clear.Bounds(), 2, 2, true).RGBAAt(0, 0); got != (color.RGBA{255, 255, 255, 255}) {
		t.Fatalf("lo transparente sobre blanco quedó %v", got)
	}
}

func TestSinMemoriaNoDecodifica(t *testing.T) {
	// Sin memoria para ella, la imagen se rechaza antes de decodificar y el turno queda libre.
	before := tope.Heavy
	tope.Heavy = tope.NewMemory(1 << 20)
	defer func() { tope.Heavy = before }()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 600, 600))); err != nil {
		t.Fatal(err)
	}
	for range turnSlots + 1 {
		var full *tope.MemoryError
		m, err := Open(context.Background(), b.Bytes(), all)
		if err == nil {
			m.Close() // una tarea propia corre sola en la parte de fondo
		} else if !errors.As(err, &full) {
			t.Fatal(err)
		}
	}
}

// Los casos del releído: cada uno costaba más de lo que se cobraba.
func TestInspectHuecosDelReleido(t *testing.T) {
	var gray bytes.Buffer
	if err := png.Encode(&gray, image.NewGray(image.Rect(0, 0, 1000, 1000))); err != nil {
		t.Fatal(err)
	}
	plain := gray.Bytes()
	chunk := func(name string, body []byte) []byte { // el CRC no se mira antes de decodificar
		return append(append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), name...), append(body, 0, 0, 0, 0)...)
	}
	transparent := append(append(append([]byte{}, plain[:33]...), chunk("tRNS", []byte{0, 0})...), plain[33:]...)
	a, errA := Inspect(plain, all)
	b, errB := Inspect(transparent, all)
	if errA != nil || errB != nil || b.Cost-a.Cost < 3_000_000 {
		t.Errorf("gris con tRNS: %d contra %d (%v, %v)", b.Cost, a.Cost, errA, errB)
	}
	padded := append(append(append([]byte{}, plain[:8]...), chunk("juNk", make([]byte, 16))...), plain[8:]...)
	if _, err := Inspect(padded, all); !errors.Is(err, ErrBroken) {
		t.Errorf("IHDR detrás de relleno: %v", err)
	}
	if _, err := Inspect(jpegHeader(0xc0, 100, 100, 0x44, 0x11, 0x11), all); !errors.Is(err, ErrSampling) {
		t.Errorf("muestreo raro: %v", err)
	}
	scans := jpegHeader(0xc2, 100, 100, 0x11)
	for range maxScans {
		scans = append(scans, 0xff, 0xda, 0, 2)
	}
	if _, err := Inspect(scans, all); !errors.Is(err, ErrScans) {
		t.Errorf("demasiadas pasadas: %v", err)
	}
	for name, data := range map[string]string{"WebP": "RIFF\x04\x00\x00\x00WEBPVP8 ", "GIF": "GIF89a\x01\x00\x01\x00"} {
		if _, err := Inspect([]byte(data), all); !errors.Is(err, ErrFormat) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestHeaderSize(t *testing.T) {
	for name, c := range map[string]struct {
		data string
		w, h int
	}{
		"gif":  {"GIF89a\x08\x00\x06\x00", 8, 6},
		"vp8x": {"RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00\xff\x04\x00\x1f\x03\x00", 1280, 800},
	} {
		if w, h, _, ok := HeaderSize([]byte(c.data)); !ok || w != c.w || h != c.h {
			t.Errorf("%s: %d×%d %v", name, w, h, ok)
		}
	}
}
