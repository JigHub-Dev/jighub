package gallery_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"

	"jighub/internal/gallery"
)

func TestSocialCardEncajaSinRecortarNiAmpliar(t *testing.T) {
	fondo := color.RGBA{R: 0xF3, G: 0xF4, B: 0xF6, A: 0xFF}
	blanco := color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	for name, c := range map[string]struct {
		w, h          int
		dentro, fuera image.Point
	}{
		// pngOf es transparente: sobre blanco, se distingue del fondo gris.
		"apaisada": {1280, 720, image.Pt(41, 1), image.Pt(38, 1)},
		"alta":     {100, 2000, image.Pt(600, 1), image.Pt(580, 1)},
		"pequeña":  {400, 200, image.Pt(401, 216), image.Pt(398, 216)},
	} {
		out, err := gallery.SocialCard(context.Background(), pngOf(t, c.w, c.h))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		img, err := png.Decode(bytes.NewReader(out))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if b := img.Bounds(); b.Dx() != 1200 || b.Dy() != 630 {
			t.Errorf("%s: tamaño %v", name, b)
		}
		if got := color.RGBAModel.Convert(img.At(c.dentro.X, c.dentro.Y)); got != blanco {
			t.Errorf("%s: en %v se esperaba la imagen: %v", name, c.dentro, got)
		}
		if got := color.RGBAModel.Convert(img.At(c.fuera.X, c.fuera.Y)); got != fondo {
			t.Errorf("%s: en %v se esperaba el fondo: %v", name, c.fuera, got)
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
