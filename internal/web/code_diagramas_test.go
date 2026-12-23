package web

import (
	"strings"
	"testing"

	"jighub/internal/md"
)

func TestDiagramMarkdownCannotBeClosedFromInside(t *testing.T) {
	src := []byte("graph TD\nA-->B\n~~~~\n```\n<script>alert(1)</script>\n")
	out, err := md.RenderReadme(diagramMarkdown(src), md.HTMLOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(out, `<figure class="diagrama">`) != 1 || strings.Contains(out, "<script") || !strings.HasSuffix(strings.TrimSpace(out), "</figure>") {
		t.Errorf("se salió del bloque: %s", out)
	}
}
