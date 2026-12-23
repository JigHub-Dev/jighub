package md

import (
	"strings"
	"testing"
)

func TestEnlaceALineas(t *testing.T) {
	out, err := RenderReadme([]byte("[a](main.go#L10) [b](docs/x.md#L3-L5) [c](x.md#l3)\n"), HTMLOptions{RawBase: "/e/p/crudo/@3", FileBase: "/e/p/archivo/@3"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="/e/p/archivo/@3/main.go?fuente=1#L10"`, `href="/e/p/archivo/@3/docs/x.md?fuente=1#L3-L5"`, `href="/e/p/archivo/@3/x.md#u-l3"`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %s en %s", want, out)
		}
	}
}

func TestEnlaceCrudoYPlano(t *testing.T) {
	out, err := RenderReadme([]byte("[a](x.zip?raw=true) [b](y.md?plain=1) [c](z.md?plain=1#L2)\n"), HTMLOptions{RawBase: "/e/p/crudo/@3", FileBase: "/e/p/archivo/@3"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`href="/e/p/crudo/@3/x.zip"`, `href="/e/p/archivo/@3/y.md?fuente=1"`, `href="/e/p/archivo/@3/z.md?fuente=1#L2"`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %s en %s", want, out)
		}
	}
}

func TestImagenPorTema(t *testing.T) {
	out, err := RenderReadme([]byte("![a](logo.png#gh-dark-mode-only) ![b](claro.png#gh-light-mode-only) ![c](x.png#otra)\n"), HTMLOptions{RawBase: "/e/p/crudo/@3", FileBase: "/e/p/archivo/@3"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`src="/e/p/crudo/@3/logo.png#gh-dark-mode-only"`, `src="/e/p/crudo/@3/claro.png#gh-light-mode-only"`, `src="/e/p/crudo/@3/x.png"`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %s en %s", want, out)
		}
	}
}
