package gallery_test

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"

	"jighub/internal/gallery"
)

// El logo se sirve público: sale recodificado, sin la ubicación ni nada escondido tras la imagen.
func TestPrepareLogoRecodifica(t *testing.T) {
	src := append(jpegWithExif(t, 600, 300, 1), []byte("<script>alert(1)</script>")...)
	out, err := gallery.PrepareLogo(context.Background(), src)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(out, []byte("GPS-SECRETO")) || bytes.Contains(out, []byte("<script>")) {
		t.Error("lo que venía escondido sigue ahí")
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 256 || b.Dy() != 128 {
		t.Errorf("tamaño %v, quiero 256x128", b)
	}
	for name, bad := range map[string][]byte{"html": []byte("<svg onload=alert(1)>"), "solo la firma": []byte("\x89PNG\r\n\x1a\n<html>")} {
		if _, err := gallery.PrepareLogo(context.Background(), bad); err == nil {
			t.Errorf("%s: se aceptó", name)
		}
	}
}

// Una tira muy larga cabe en 64 KB y en 4 megapíxeles, pero reducirla pide cientos de MB: se rechaza antes de decodificar.
func TestPrepareLogoRechazaTiras(t *testing.T) {
	var tira bytes.Buffer
	if err := png.Encode(&tira, image.NewGray(image.Rect(0, 0, 1, 100_000))); err != nil {
		t.Fatal(err)
	}
	if _, err := gallery.PrepareLogo(context.Background(), tira.Bytes()); err != gallery.ErrLogoPixels {
		t.Errorf("tira de 1x100000: %v", err)
	}
	if _, err := gallery.PrepareCover(context.Background(), tira.Bytes()); err != gallery.ErrPixels {
		t.Errorf("portada de 1x100000: %v", err)
	}
}
