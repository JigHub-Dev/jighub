package gallery_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"reflect"
	"testing"

	"jighub/internal/gallery"
)

func TestLeadsSoloLasImagenesDelTroncoAntesDelTexto(t *testing.T) {
	src := "# Proyecto\n\n[![ci](https://img.shields.io/badge/a-b.svg)](x) ![fuera](https://ejemplo.com/a.png) ![v](logo.svg) ![g](demo.gif) ![i](badges/x.png)\n\n" +
		"<p align=\"center\"><img src=\"./docs/img/portada.webp\" alt=\"El roble\"></p>\n\nUn proyecto.\n\n![tarde](docs/tarde.png)\n"
	got, err := gallery.Leads(context.Background(), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if want := []gallery.Lead{{Path: "docs/img/portada.webp", Alt: "El roble"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
}

func TestHeroFits(t *testing.T) {
	for name, c := range map[string]struct {
		w, h int
		ok   bool
	}{"apaisada": {1200, 500, true}, "justa": {600, 461, true}, "estrecha": {599, 300, false}, "cuadrada": {800, 800, false}, "tira": {1000, 300, false}} {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, c.w, c.h))); err != nil {
			t.Fatal(err)
		}
		if gallery.HeroFits(b.Bytes()) != c.ok {
			t.Errorf("%s (%dx%d): se esperaba %v", name, c.w, c.h, c.ok)
		}
	}
}
