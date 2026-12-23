package md

import (
	"strings"
	"testing"
)

func TestVideoDeImagen(t *testing.T) {
	out, err := RenderReadme([]byte("![La demo \"1\"](demo.mp4)\n\n![foto](foto.png) ![fuera](../../x.webm) ![otro](https://example.org/v.mp4)\n"),
		HTMLOptions{Dir: "docs", RawBase: "/e/p/crudo/@3", FileBase: "/e/p/archivo/@3"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `<video src="/e/p/crudo/@3/docs/demo.mp4" controls="" preload="metadata" aria-label="La demo &quot;1&quot;"></video>`) {
		t.Errorf("sin reproductor: %s", out)
	}
	if strings.Count(out, "<video") != 1 || strings.Contains(out, "x.webm") {
		t.Errorf("de más: %s", out)
	}
	assertSafe(t, "vídeo", out)
}

func TestAudioDeImagenEsUnEnlace(t *testing.T) {
	out, err := RenderReadme([]byte("![La voz](voz.mp3) ![](otra.ogg)\n"), HTMLOptions{RawBase: "/e/p/crudo/@3", FileBase: "/e/p/archivo/@3"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="/e/p/archivo/@3/voz.mp3">La voz</a>`, `href="/e/p/archivo/@3/otra.ogg">otra.ogg</a>`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %s en %s", want, out)
		}
	}
	if strings.Contains(out, "<img") {
		t.Error(out)
	}
}
