package md

import (
	"strings"
	"testing"
)

func TestRenderWithRewritesRelativeLinks(t *testing.T) {
	src := []byte("[doc](docs/a.md) [sube](../x.md) [raíz](/CLAUDE.md#top) [fuera](../../../etc/passwd) [web](https://ejemplo.com) [ancla](#uso)\n\n![logo](img/l.png)\n")
	html, err := RenderWith(src, Options{Dir: "docs/diseno", FileBase: "/e/p/archivo/@5", RawBase: "/e/p/crudo/@5"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`href="/e/p/archivo/@5/docs/diseno/docs/a.md"`,
		`href="/e/p/archivo/@5/docs/x.md"`,
		`href="/e/p/archivo/@5/CLAUDE.md#top"`,
		`href="#"`,
		`rel="noopener noreferrer nofollow ugc" href="https://ejemplo.com"`,
		`href="#uso"`,
		`src="/e/p/crudo/@5/docs/diseno/img/l.png"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("falta %s en:\n%s", want, html)
		}
	}
}

func TestRenderWithStaysSafe(t *testing.T) {
	html, err := RenderWith([]byte("[x](javascript:alert(1)) <script>alert(1)</script>\n"), Options{FileBase: "/e/p/archivo/@1", RawBase: "/e/p/crudo/@1"})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "<script") || strings.Contains(html, "javascript:") {
		t.Errorf("html inseguro: %s", html)
	}
}
