package avatar

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

// halves es una imagen de w×h con la mitad izquierda roja y la derecha azul.
func halves(w, h int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{R: 255, A: 255}
			if x >= w/2 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func asJPEG(t *testing.T, img image.Image) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// conExif mete un EXIF con orientación y un texto que hace de ubicación justo detrás del SOI.
func conExif(j []byte, orient uint16, secreto string) []byte {
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01")
	tiff = binary.BigEndian.AppendUint16(tiff, orient)
	tiff = append(tiff, 0, 0, 0, 0, 0, 0)
	seg := append([]byte("Exif\x00\x00"), tiff...)
	seg = append(seg, secreto...)
	out := []byte{0xff, 0xd8, 0xff, 0xe1}
	out = binary.BigEndian.AppendUint16(out, uint16(len(seg)+2))
	return append(append(out, seg...), j[2:]...)
}

func decode(t *testing.T, b []byte) image.Image {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	return img
}

func isRed(c color.Color) bool { r, _, b, _ := c.RGBA(); return r > 0x8000 && b < 0x8000 }

func TestProcessRecortaYReduce(t *testing.T) {
	p, err := Process(context.Background(), asJPEG(t, halves(1200, 800)), Crop{X: 0, Y: 0, Size: 600})
	if err != nil {
		t.Fatal(err)
	}
	large, small := decode(t, p.Large), decode(t, p.Small)
	if large.Bounds().Dx() != Large || large.Bounds().Dy() != Large || small.Bounds().Dx() != Small {
		t.Fatalf("tamaños %v y %v", large.Bounds(), small.Bounds())
	}
	if !isRed(large.At(10, 200)) || !isRed(large.At(390, 200)) {
		t.Fatal("el recorte de la mitad izquierda debe ser todo rojo")
	}
	if p.ContentType != "image/jpeg" || len(p.Hash) != 32 {
		t.Fatalf("tipo %q hash %q", p.ContentType, p.Hash)
	}
}

func TestProcessQuitaMetadatosYEndereza(t *testing.T) {
	// Orientación 6: hay que girar 90° a la derecha, así que lo que estaba a la izquierda queda arriba.
	in := conExif(asJPEG(t, halves(600, 600)), 6, "GPS-25.7617,-80.1918")
	p, err := Process(context.Background(), in, Crop{})
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range [][]byte{p.Large, p.Small} {
		if bytes.Contains(out, []byte("GPS-25")) || bytes.Contains(out, []byte("Exif")) {
			t.Fatal("la foto guardada conserva metadatos")
		}
	}
	img := decode(t, p.Large)
	if !isRed(img.At(200, 10)) || isRed(img.At(200, 390)) {
		t.Fatal("la foto no se enderezó")
	}
}

func TestProcessRecorteDeFotoTumbada(t *testing.T) {
	// 800×600 con orientación 6 se ve como 600×800; el cuadrado de arriba sale de la parte izquierda (roja).
	p, err := Process(context.Background(), conExif(asJPEG(t, halves(800, 600)), 6, ""), Crop{X: 0, Y: 0, Size: 400})
	if err != nil {
		t.Fatal(err)
	}
	img := decode(t, p.Large)
	if !isRed(img.At(200, 200)) || !isRed(img.At(200, 390)) {
		t.Fatal("el recorte no respeta la orientación")
	}
}

// bomba es un PNG diminuto cuya cabecera declara w×h píxeles.
func bomba(w, h uint32) []byte {
	ihdr := binary.BigEndian.AppendUint32([]byte("IHDR"), w)
	ihdr = binary.BigEndian.AppendUint32(ihdr, h)
	ihdr = append(ihdr, 8, 6, 0, 0, 0)
	out := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d")
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

func TestProcessRechazaTrampas(t *testing.T) {
	var ok bytes.Buffer
	if err := png.Encode(&ok, halves(10, 10)); err != nil {
		t.Fatal(err)
	}
	svg := []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for _, c := range []struct {
		nombre string
		data   []byte
		want   error
	}{
		{"bomba de píxeles", bomba(100000, 100000), ErrPixels},
		{"bomba dentro del lado máximo", bomba(8000, 8000), ErrPixels},
		{"SVG con guion, se llame como se llame", svg, ErrType},
		{"HTML con extensión de imagen", []byte("<!doctype html><script>alert(1)</script>"), ErrType},
		{"firma de PNG y nada más", []byte("\x89PNG\r\n\x1a\nno es una imagen"), ErrBroken},
		{"imagen cortada", ok.Bytes()[:40], ErrBroken},
		{"demasiado pesada", make([]byte, MaxBytes+1), ErrSize},
		{"vacía", nil, ErrType},
	} {
		if _, err := Process(context.Background(), c.data, Crop{}); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, quería %v", c.nombre, err, c.want)
		}
	}
}

// Un archivo que además de imagen es otra cosa (políglota) pierde lo que sobra al recodificar.
func TestProcessNoCopiaLoQueSigueALaImagen(t *testing.T) {
	in := append(asJPEG(t, halves(100, 100)), []byte("<script>alert(1)</script>")...)
	p, err := Process(context.Background(), in, Crop{})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(p.Large, []byte("<script>")) {
		t.Fatal("la foto guardada arrastra bytes del original")
	}
}

// Los números del recorte llegan de un formulario: ni los enormes ni los negativos pueden pedir un cuadrado fuera de la imagen.
func TestProcessRecorteImposible(t *testing.T) {
	var png10 bytes.Buffer
	if err := png.Encode(&png10, image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []Crop{
		{math.MaxInt, math.MaxInt, 300000},
		{math.MaxInt, 0, 1},
		{0, math.MaxInt, 10},
		{0, 0, math.MaxInt},
		{1, 1, math.MaxInt},
		{math.MinInt, math.MinInt, math.MinInt},
		{-1, -1, 5},
		{8, 8, 3},
	} {
		if r := square(c, 10, 10); r != image.Rect(0, 0, 10, 10) {
			t.Errorf("%+v: se esperaba el centro, salió %v", c, r)
		}
		p, err := Process(context.Background(), png10.Bytes(), c)
		if err != nil {
			t.Fatalf("%+v: %v", c, err)
		}
		cfg, _, err := image.DecodeConfig(bytes.NewReader(p.Large))
		if err != nil || cfg.Width != 10 || cfg.Height != 10 {
			t.Errorf("%+v: %v %+v", c, err, cfg)
		}
	}
}
