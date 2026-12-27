package gallery_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"jighub/internal/gallery"
)

// La imagen va entera y lo que no cubre toma el color de su primera y su última fila (o columna).
func TestSocialCardEncajaSinRecortarNiAmpliar(t *testing.T) {
	red, green, blue := color.RGBA{R: 0xFF, A: 0xFF}, color.RGBA{G: 0xFF, A: 0xFF}, color.RGBA{B: 0xFF, A: 0xFF}
	for name, c := range map[string]struct {
		w, h          int
		dentro, fuera image.Point
	}{
		"apaisada": {1200, 400, image.Pt(600, 315), image.Pt(600, 5)},
		"alta":     {100, 1000, image.Pt(600, 315), image.Pt(5, 5)},
		"pequeña":  {400, 200, image.Pt(600, 315), image.Pt(600, 5)},
	} {
		img := image.NewRGBA(image.Rect(0, 0, c.w, c.h))
		draw.Draw(img, img.Bounds(), image.NewUniform(green), image.Point{}, draw.Src)
		first, last := image.Rect(0, 0, c.w, c.h/10), image.Rect(0, c.h-c.h/10, c.w, c.h)
		if name == "alta" {
			first, last = image.Rect(0, 0, c.w/5, c.h), image.Rect(c.w-c.w/5, 0, c.w, c.h)
		}
		draw.Draw(img, first, image.NewUniform(red), image.Point{}, draw.Src)
		draw.Draw(img, last, image.NewUniform(blue), image.Point{}, draw.Src)
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		out, err := gallery.SocialCard(context.Background(), b.Bytes())
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		got, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := got.Bounds(); b.Dx() != 1200 || b.Dy() != 630 {
			t.Errorf("%s: tamaño %v", name, b)
		}
		if c := color.RGBAModel.Convert(got.At(c.dentro.X, c.dentro.Y)); c != green {
			t.Errorf("%s: en el centro va la imagen: %v", name, c)
		}
		if px := color.RGBAModel.Convert(got.At(c.fuera.X, c.fuera.Y)); px != red {
			t.Errorf("%s: en %v se esperaba el color del primer borde: %v", name, c.fuera, px)
		}
		far := image.Pt(1199-c.fuera.X, 629-c.fuera.Y)
		if px := color.RGBAModel.Convert(got.At(far.X, far.Y)); px != blue {
			t.Errorf("%s: en %v se esperaba el color del último borde: %v", name, far, px)
		}
	}
}

func TestSocialCardRechaza(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"SVG":                {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), gallery.ErrFormat},
		"HTML":               {[]byte("<!doctype html><script>alert(1)</script>"), gallery.ErrFormat},
		"vacío":              {nil, gallery.ErrFormat},
		"demasiados píxeles": {hugePNG(), gallery.ErrPixels},
		"cortada":            {[]byte("\x89PNG\r\n\x1a\nbasura"), gallery.ErrBroken},
	} {
		if _, err := gallery.SocialCard(context.Background(), c.data); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, quiero %v", name, err, c.want)
		}
	}
}
