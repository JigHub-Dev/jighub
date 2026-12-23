package md

import (
	"strings"
	"testing"
)

func TestIndiceEnElDocumento(t *testing.T) {
	out, err := RenderReadme([]byte("[[_TOC_]]\n\n# Uno\n\n## Dos `x` <b>\n\n# Tres\n\n[[_TOC_]]\n"), HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<a href="#u-uno">Uno</a>`, `<a href="#u-tres">Tres</a>`, `>Dos x`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	if strings.Count(out, "<ul>") != 2 || !strings.Contains(out, "<em>TOC</em>") {
		t.Errorf("una lista anidada y solo la primera marca: %s", out)
	}
	if out, _ = RenderReadme([]byte("[TOC]\n\n# A\n\n[TOC]: https://example.com\n"), HTMLOptions{}); strings.Contains(out, "<ul>") {
		t.Errorf("con definición es un enlace: %s", out)
	}
	out, err = RenderRichWith([]byte("[[_TOC_]]\n\n## Uno\n"), nil, RichOptions{Wiki: &WikiLinks{Base: "/a/b/wiki"}})
	if err != nil || !strings.Contains(out, `<a href="#u-uno">Uno</a>`) {
		t.Errorf("wiki: %v %s", err, out)
	}
}
