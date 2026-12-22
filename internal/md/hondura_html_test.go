package md

import (
	"strings"
	"testing"
)

// El HTML escrito a mano se pinta en lo que cabe; el del resto sale como texto, y ningún contenedor suyo se lo traga.
func TestHonduraConHTML(t *testing.T) {
	src := "<details><summary>antes</summary>\n\n**dentro**\n\n" + strings.Repeat("- ", maxOpenBlocks/2) +
		":::details hondo\n\n<script>alert(1)</script>\n<b>negrita</b>\n</details>\n\n```go\nx := 1\n```\n"
	page, err := readmeHTMLPage([]byte(src), HTMLOptions{Full: "/o/p/crudo/README.md"})
	if err != nil {
		t.Fatal(err)
	}
	pintado, texto, hay := strings.Cut(CopyButtons(page.HTML), depthNotice)
	if !hay || !strings.Contains(pintado, "<summary") || !strings.Contains(pintado, "</details>") {
		t.Fatalf("falta lo que sí cabe, su cierre o el aviso: %.600s", page.HTML)
	}
	for _, mal := range []string{"<script", "<b>", "<strong", "data-copiar", "<details", "data-autor"} {
		if strings.Contains(texto, mal) {
			t.Errorf("el resto salió interpretado o con botón (%s)", mal)
		}
	}
	if !strings.Contains(texto, "&lt;b&gt;negrita") || !strings.Contains(texto, `href="/o/p/crudo/README.md"`) {
		t.Errorf("falta el texto del resto o el enlace al archivo: %.600s", texto)
	}
}
