package web

import (
	"jighub/internal/web/vistas/vcodigo"
	"strings"
	"testing"
)

func TestReadmeText(t *testing.T) {
	out, ok := readmeText([]byte("Título\r\n=====\r\n\r\n<script>x</script> \u202E\r\n"), false)
	if !ok || !strings.HasPrefix(out, `<pre class="readme-texto" tabindex="0">Título`+"\n=====") {
		t.Fatalf("texto: %v %q", ok, out)
	}
	if strings.Contains(out, "<script>") || !strings.Contains(out, `data-u="U+202E"`) || strings.Contains(out, "sigue") {
		t.Errorf("escapado y marcado: %q", out)
	}
	if out, ok := readmeText([]byte("a\xc3"), true); !ok || !strings.Contains(out, ">a</pre>") || !strings.Contains(out, "sigue") {
		t.Errorf("cortado: %v %q", ok, out)
	}
	if _, ok := readmeText([]byte{0, 1, 2}, false); ok {
		t.Error("un binario no es un README")
	}
	if got := readmeName([]vcodigo.Entry{{Name: "README.txt"}, {Name: "README.rst"}}); got != "README.rst" {
		t.Errorf("preferencia: %q", got)
	}
	if got := readmeName([]vcodigo.Entry{{Name: "README.rst"}, {Name: "Readme.md"}}); got != "Readme.md" {
		t.Errorf("Markdown primero: %q", got)
	}
}
