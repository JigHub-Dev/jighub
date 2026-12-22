package md

import (
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"

	"jighub/internal/web/static"
)

// Suggest dice sobre qué línea se escribió un comentario por línea: con ella, un bloque ```suggestion se pinta como un cambio
// propuesto (la línea de antes y la de después) con un parche que se puede copiar. Sin ella el bloque es un código cualquiera.
type Suggest struct {
	Path     string // archivo comentado
	Line     int    // línea (lado nuevo) que reemplaza la sugerencia
	Original string // texto de esa línea cuando se comentó
	// Apply, si no está vacío, es la dirección a la que se envía «Aplicar sugerencia» (quien mira puede aplicarla); Note es lo que
	// pasa al pulsarlo, si hace falta decirlo.
	Apply string
	Note  string
	// Blocked, si no está vacío, dice por qué quien mira no puede aplicarla en esta instalación: el botón sale deshabilitado.
	Blocked string
}

// suggestionBlocksHere es SuggestionBlocks en este proceso (ver aparte.go).
func suggestionBlocksHere(src []byte) ([][]string, error) {
	var out [][]string
	var doc ast.Node
	if read, err := study(src, func() { doc, _ = parseCapped(rich.Parser(), src, newContext) }); !read {
		return nil, err
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if fb, ok := n.(*ast.FencedCodeBlock); ok && entering && langOf(fb, src) == "suggestion" {
			out = append(out, suggestionLines(codeText(fb, src)))
		}
		return ast.WalkContinue, nil
	})
	return out, nil
}

// maxSuggestOriginal es el largo máximo de la línea original: el contexto del comentario recorta las más largas, y un parche
// sobre una línea recortada no aplicaría.
const maxSuggestOriginal = 380

func (s *Suggest) usable() bool {
	return s != nil && s.Path != "" && s.Line > 0 && len(s.Original) <= maxSuggestOriginal && !strings.ContainsAny(s.Path, "\r\n")
}

// suggestionLines separa el cuerpo de un bloque suggestion en líneas; un bloque vacío es «borrar la línea».
func suggestionLines(body []byte) []string {
	t := strings.TrimSuffix(string(body), "\n")
	if t == "" {
		return nil
	}
	return strings.Split(t, "\n")
}

// patch es el parche unificado que aplica la sugerencia (`patch -p1` o `git apply` desde la raíz del proyecto).
func (s *Suggest) patch(newLines []string) string {
	var b strings.Builder
	b.WriteString("--- a/" + s.Path + "\n+++ b/" + s.Path + "\n")
	start := s.Line
	if len(newLines) == 0 {
		start = s.Line - 1
	}
	b.WriteString("@@ -" + strconv.Itoa(s.Line) + ",1 +" + strconv.Itoa(start) + "," + strconv.Itoa(len(newLines)) + " @@\n")
	b.WriteString("-" + s.Original + "\n")
	for _, l := range newLines {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

// writeSuggestion pinta el bloque de sugerencia completo; block es su posición entre los del texto.
func writeSuggestion(w util.BufWriter, s *Suggest, body []byte, block int) {
	nl := suggestionLines(body)
	esc := MarkHidden // quien aplica la sugerencia ve también lo que no se vería
	// Lo que se puede aplicar es lo que se vio: con data-visto la actualización en vivo no cambia esta figura (web/src/js/visto.js).
	seen := ""
	if s.Apply != "" && s.Blocked == "" {
		id, _, _ := strings.Cut(s.Apply, "?")
		seen = ` data-visto="` + escAttr(id+"#"+strconv.Itoa(block)) + `" data-avisa`
	}
	_, _ = w.WriteString(`<figure class="sugerencia"` + seen + `><figcaption class="sugerencia-cab"><span class="sugerencia-titulo"><svg class="i" aria-hidden="true" focusable="false"><use href="` +
		escAttr(static.URL("iconos.svg")) + `#pencil"></use></svg><span>Cambio sugerido</span></span><span class="sugerencia-donde mono">` +
		esc(s.Path) + `:` + strconv.Itoa(s.Line) + `</span>`)
	// Como en los README: sin botón si el parche llevaría algo que no se ve.
	patch := s.patch(nl)
	if _, hidden := CopyableText(patch); !hidden && !hollow(patch) && !stacked(patch) {
		_, _ = w.WriteString(`<button type="button" class="btn btn-fantasma btn-pequeno" data-copiar="` + escAttr(patch) +
			`" data-copiado="Parche copiado. Aplícalo con patch -p1 desde la raíz del proyecto.">Copiar parche</button>`)
	}
	switch {
	case s.Blocked != "":
		_, _ = w.WriteString(`<button type="button" class="btn btn-secundario btn-pequeno" disabled>Aplicar sugerencia</button>`)
	case s.Apply != "":
		_, _ = w.WriteString(`<form class="sugerencia-aplicar" method="post" hx-boost="false" action="` + escAttr(s.Apply) + `"><input type="hidden" name="bloque" value="` +
			strconv.Itoa(block) + `"><button type="submit" class="btn btn-secundario btn-pequeno">Aplicar sugerencia</button></form>`)
	}
	_, _ = w.WriteString("</figcaption>\n")
	_, _ = w.WriteString(`<pre class="sugerencia-diff" tabindex="0"><code>`)
	_, _ = w.WriteString(`<span class="sg-lin sg-del"><span class="sg-signo" aria-hidden="true">−</span><span class="sr">Quitar: </span>` + esc(s.Original) + `</span>` + "\n")
	if len(nl) == 0 {
		_, _ = w.WriteString(`<span class="sg-lin sg-nada"><span class="sg-signo" aria-hidden="true"></span>(la línea se borra)</span>` + "\n")
	}
	for _, l := range nl {
		_, _ = w.WriteString(`<span class="sg-lin sg-add"><span class="sg-signo" aria-hidden="true">+</span><span class="sr">Poner: </span>` + esc(l) + `</span>` + "\n")
	}
	_, _ = w.WriteString("</code></pre>")
	if s.Blocked != "" {
		_, _ = w.WriteString(`<p class="sugerencia-pie">` + esc(s.Blocked) + `</p>`)
	} else if s.Apply != "" && s.Note != "" {
		_, _ = w.WriteString(`<p class="sugerencia-pie">` + esc(s.Note) + `</p>`)
	}
	_, _ = w.WriteString("</figure>\n")
}
