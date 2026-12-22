package md

import (
	"context"
	"strings"
	"testing"
)

func TestRenderDropsRawHTMLAndUnsafeLinks(t *testing.T) {
	out, err := Render(context.Background(), []byte("# Título\n\n<script>alert(1)</script>\n\n[x](javascript:alert(1)) y [ok](https://jig.dev)\n\n| a | b |\n|---|---|\n| 1 | 2 |\n"))
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<script", "javascript:"} {
		if strings.Contains(out, bad) {
			t.Errorf("la salida contiene %q: %s", bad, out)
		}
	}
	for _, want := range []string{`<h2 id="titulo">`, `rel="noopener noreferrer nofollow ugc" href="https://jig.dev"`, `<table tabindex="0">`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en: %s", want, out)
		}
	}
}
