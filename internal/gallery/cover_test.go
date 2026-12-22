package gallery_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"testing"

	"jighub/internal/gallery"
)

// jpegWithExif es un JPEG de w×h con un bloque EXIF: orientación `orientation` y un texto que no debe sobrevivir.
func jpegWithExif(t *testing.T, w, h, orientation int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	tiff := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x01\x01\x12\x00\x03\x00\x00\x00\x01\x00\x00\x00\x00\x00\x00\x00\x00")
	binary.BigEndian.PutUint16(tiff[18:], uint16(orientation))
	payload := append(append([]byte("Exif\x00\x00"), tiff...), []byte("GPS-SECRETO 4.60 N 74.08 W")...)
	seg := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(seg[2:], uint16(len(payload)+2))
	out := append([]byte{}, b.Bytes()[:2]...)
	out = append(out, append(seg, payload...)...)
	return append(out, b.Bytes()[2:]...)
}

func decoded(t *testing.T, c gallery.Cover) image.Image {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(c.Data))
	if err != nil {
		t.Fatalf("lo guardado no es un JPEG: %v", err)
	}
	return img
}

func TestPrepareCoverRecodificaSinMetadatos(t *testing.T) {
	src := jpegWithExif(t, 2000, 1000, 1)
	if !bytes.Contains(src, []byte("GPS-SECRETO")) {
		t.Fatal("la muestra no lleva el metadato")
	}
	c, err := gallery.PrepareCover(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(c.Data, []byte("GPS-SECRETO")) || bytes.Contains(c.Data, []byte("Exif")) {
		t.Error("los metadatos siguen ahí")
	}
	if b := decoded(t, c).Bounds(); b.Dx() != 1280 || b.Dy() != 640 {
		t.Errorf("tamaño %v, quiero 1280x640", b)
	}
	if len(c.Version) != 16 {
		t.Errorf("versión %q", c.Version)
	}
}

func TestPrepareCoverAplicaLaOrientacion(t *testing.T) {
	c, err := gallery.PrepareCover(context.Background(), jpegWithExif(t, 600, 400, 6)) // la cámara de lado
	if err != nil {
		t.Fatal(err)
	}
	if b := decoded(t, c).Bounds(); b.Dx() != 400 || b.Dy() != 600 {
		t.Errorf("tamaño %v, quiero 400x600", b)
	}
}

func TestPrepareCoverTransparenciaSobreBlancoYGif(t *testing.T) {
	var p bytes.Buffer
	_ = png.Encode(&p, image.NewRGBA(image.Rect(0, 0, 40, 30))) // todo transparente
	c, err := gallery.PrepareCover(context.Background(), p.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := decoded(t, c).At(20, 15).RGBA(); r>>8 < 250 || g>>8 < 250 || b>>8 < 250 {
		t.Errorf("lo transparente salió %d %d %d, no blanco", r>>8, g>>8, b>>8)
	}
	var g bytes.Buffer
	_ = gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 20, 10), color.Palette{color.Black, color.White}), nil)
	c, err = gallery.PrepareCover(context.Background(), g.Bytes())
	if err != nil {
		t.Fatalf("GIF: %v", err)
	}
	if b := decoded(t, c).Bounds(); b.Dx() != 20 || b.Dy() != 10 {
		t.Errorf("GIF: tamaño %v", b)
	}
}

// hugePNG declara una imagen de 20000×20000 en unos pocos bytes.
func hugePNG() []byte {
	ihdr := []byte("IHDR\x00\x00\x4e\x20\x00\x00\x4e\x20\x08\x02\x00\x00\x00")
	out := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0d")
	out = append(out, ihdr...)
	return binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(ihdr))
}

func TestPrepareCoverRechaza16Bits(t *testing.T) {
	for nombre, img := range map[string]image.Image{
		"gris":     image.NewGray16(image.Rect(0, 0, 8, 8)),
		"color":    image.NewRGBA64(image.Rect(0, 0, 8, 8)),
		"con alfa": image.NewNRGBA64(image.Rect(0, 0, 8, 8)),
	} {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		if _, err := gallery.PrepareCover(context.Background(), b.Bytes()); !errors.Is(err, gallery.ErrDepth) {
			t.Errorf("%s: %v, quiero ErrDepth", nombre, err)
		}
	}
}

func TestPrepareCoverRechaza(t *testing.T) {
	for name, c := range map[string]struct {
		data []byte
		want error
	}{
		"vacío":              {nil, gallery.ErrEmpty},
		"texto llamado .png": {[]byte("<?php echo 1; ?>"), gallery.ErrFormat},
		"SVG":                {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), gallery.ErrFormat},
		"demasiado pesada":   {append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, gallery.MaxUploadBytes)...), gallery.ErrTooBig},
		"demasiados píxeles": {hugePNG(), gallery.ErrPixels},
		"cortada":            {[]byte("\x89PNG\r\n\x1a\nbasura"), gallery.ErrBroken},
	} {
		if _, err := gallery.PrepareCover(context.Background(), c.data); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, quiero %v", name, err, c.want)
		}
	}
}
