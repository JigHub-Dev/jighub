package web

import (
	"context"
	"html"
	"path"
	"strings"

	"jighub/internal/ocultos"
	"jighub/internal/textos"
)

// Un README en texto se enseña como texto preformateado. Un reStructuredText, un AsciiDoc o un Org pasa a Markdown
// (internal/marcado) y se pinta como tal; solo si no es UTF-8 o no cabe entero sale como texto.

// plainReadmeNames son los nombres que valen de README además de los de Markdown, en orden de preferencia.
var plainReadmeNames = []string{"readme.rst", "readme.adoc", "readme.asciidoc", "readme.org", "readme.txt"}

func plainReadme(file string) bool {
	switch strings.ToLower(path.Ext(file)) {
	case ".txt", ".rst", ".adoc", ".asciidoc", ".org":
		return true
	}
	return false
}

// readmeText es el HTML del texto tal cual, escapado y con los caracteres que no se ven marcados. cut dice que data es solo el
// principio. Falso si no es texto. El aviso de que sigue sale en español.
func readmeText(data []byte, cut bool) (string, bool) { return readmeTextIn(codigoEditarES, data, cut) }

// readmeTextIn es readmeText con el aviso en el idioma de ctx; quien guarde su HTML tiene que llevar el idioma en la clave.
func readmeTextIn(ctx context.Context, data []byte, cut bool) (string, bool) {
	data, _ = decodeText(data, cut)
	if cut {
		data = wholeRunes(data)
	}
	if !textHead(data) {
		return "", false
	}
	lines := strings.Split(html.EscapeString(strings.ReplaceAll(string(data), "\r\n", "\n")), "\n")
	for i := range lines {
		lines[i] = ocultos.MarkHTML(lines[i])
	}
	out := `<pre class="readme-texto" tabindex="0">` + strings.Join(lines, "\n") + `</pre>`
	if cut {
		out += `<p>` + html.EscapeString(textos.CodigoEditarReadmeSigue.T(ctx)) + `</p>`
	}
	return out, true
}
