package md

import (
	"context"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/util"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/static"
)

// Suggest dice sobre qué líneas se escribió un comentario por línea: con ellas, un bloque ```suggestion se pinta como un cambio
// propuesto (lo de antes y lo de después) con un parche que se puede copiar. Sin ellas el bloque es un código cualquiera.
type Suggest struct {
	Path     string // archivo comentado
	Start    int    // primera línea del rango que reemplaza la sugerencia; 0, solo Line
	Line     int    // línea (lado nuevo) que reemplaza la sugerencia, o la última del rango
	Original string // texto de esas líneas cuando se comentó, unidas con "\n"
	// Apply, si no está vacío, es la dirección a la que se envía «Aplicar sugerencia» (quien mira puede aplicarla); Note es lo que
	// pasa al pulsarlo, si hace falta decirlo.
	Apply string
	Note  string
	// Blocked, si no está vacío, dice por qué quien mira no puede aplicarla en esta instalación: el botón sale deshabilitado.
	Blocked string
	// Lang es el idioma de quien mira; vacío, el de la instalación.
	Lang string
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

// first es la primera línea que se reemplaza.
func (s *Suggest) first() int {
	if s.Start > 0 && s.Start < s.Line {
		return s.Start
	}
	return s.Line
}

// originals son las líneas que se reemplazan.
func (s *Suggest) originals() []string { return strings.Split(s.Original, "\n") }

// maxSuggestOriginal es el largo máximo de cada línea original: el contexto del comentario recorta las más largas, y un parche
// sobre una línea recortada no aplicaría.
const maxSuggestOriginal = 380

func (s *Suggest) usable() bool {
	if s == nil || s.Path == "" || s.Line <= 0 || strings.ContainsAny(s.Path, "\r\n") {
		return false
	}
	lines := s.originals()
	for _, l := range lines {
		if len(l) > maxSuggestOriginal {
			return false
		}
	}
	return len(lines) == s.Line-s.first()+1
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
	first, old := s.first(), s.originals()
	start := first
	if len(newLines) == 0 {
		start = first - 1
	}
	b.WriteString("@@ -" + strconv.Itoa(first) + "," + strconv.Itoa(len(old)) + " +" + strconv.Itoa(start) + "," + strconv.Itoa(len(newLines)) + " @@\n")
	for _, l := range old {
		b.WriteString("-" + l + "\n")
	}
	for _, l := range newLines {
		b.WriteString("+" + l + "\n")
	}
	return b.String()
}

// LoteForm es el id del formulario de la página (GET a la lista de web/sugerencias_lote.go) que recoge las marcadas en el diff o
// en la conversación; sin él, ni la casilla ni el botón hacen nada.
const LoteForm = "lote-sugerencias"

// writeBatchPick pinta la casilla «Añadir al lote» y el botón que lleva a la lista con las marcadas. El valor es el de las casillas
// de la lista: comentario, revisión vista y, si no es el primero, bloque.
func writeBatchPick(ctx context.Context, w util.BufWriter, apply string, block int) {
	i := strings.LastIndex(apply, "/sugerencia/")
	if i < 0 {
		return
	}
	id, rev, ok := strings.Cut(apply[i+len("/sugerencia/"):], "?rev=")
	if !ok {
		return
	}
	// Apply puede llevar más parámetros detrás (conv añade &version=): el valor de la casilla acaba en la revisión.
	rev, _, _ = strings.Cut(rev, "&")
	value := id + ":" + rev
	if block > 0 {
		value += ":" + strconv.Itoa(block)
	}
	_, _ = w.WriteString(`<label class="sugerencia-lote"><input type="checkbox" form="` + LoteForm + `" name="s" value="` + escAttr(value) +
		`">` + textos.RevisionTroncoMdAlLote.T(ctx) + `</label><button type="submit" form="` + LoteForm + `" class="btn btn-fantasma btn-pequeno">` + textos.RevisionTroncoMdRevisarLote.T(ctx) + `</button>`)
}

// writeSuggestion pinta el bloque de sugerencia completo; block es su posición entre los del texto.
func writeSuggestion(w util.BufWriter, s *Suggest, body []byte, block int) {
	ctx := idioma.Con(context.Background(), s.Lang)
	nl := suggestionLines(body)
	esc := MarkHidden // quien aplica la sugerencia ve también lo que no se vería
	// Lo que se puede aplicar es lo que se vio: con data-visto la actualización en vivo no cambia esta figura (web/src/js/visto.js).
	seen := ""
	if s.Apply != "" && s.Blocked == "" {
		id, _, _ := strings.Cut(s.Apply, "?")
		seen = ` data-visto="` + escAttr(id+"#"+strconv.Itoa(block)) + `" data-avisa`
	}
	where, old := strconv.Itoa(s.Line), s.originals()
	if s.first() < s.Line {
		where = strconv.Itoa(s.first()) + "–" + where
	}
	_, _ = w.WriteString(`<figure class="sugerencia"` + seen + `><figcaption class="sugerencia-cab"><span class="sugerencia-titulo"><svg class="i" aria-hidden="true" focusable="false"><use href="` +
		escAttr(static.URL("iconos.svg")) + `#pencil"></use></svg><span>` + textos.RevisionTroncoMdCambioSugerido.T(ctx) + `</span></span><span class="sugerencia-donde mono">` +
		esc(s.Path) + `:` + where + `</span>`)
	// Como en los README: sin botón si el parche llevaría algo que no se ve.
	patch := s.patch(nl)
	if _, hidden := CopyableText(patch); !hidden && !hollow(patch) && !stacked(patch) {
		_, _ = w.WriteString(`<button type="button" class="btn btn-fantasma btn-pequeno" data-copiar="` + escAttr(patch) +
			`" data-copiado="` + escAttr(textos.RevisionTroncoMdParcheCopiado.T(ctx)) + `">` + textos.RevisionTroncoMdCopiarParche.T(ctx) + `</button>`)
	}
	switch {
	case s.Blocked != "":
		_, _ = w.WriteString(`<button type="button" class="btn btn-secundario btn-pequeno" disabled>` + textos.RevisionTroncoMdAplicar.T(ctx) + `</button>`)
	case s.Apply != "":
		_, _ = w.WriteString(`<form class="sugerencia-aplicar" method="post" hx-boost="false" action="` + escAttr(s.Apply) + `"><input type="hidden" name="bloque" value="` +
			strconv.Itoa(block) + `"><button type="submit" class="btn btn-secundario btn-pequeno">` + textos.RevisionTroncoMdAplicar.T(ctx) + `</button></form>`)
		writeBatchPick(ctx, w, s.Apply, block)
	}
	_, _ = w.WriteString("</figcaption>\n")
	_, _ = w.WriteString(`<pre class="sugerencia-diff" tabindex="0"><code>`)
	for _, l := range old {
		_, _ = w.WriteString(`<span class="sg-lin sg-del"><span class="sg-signo" aria-hidden="true">−</span><span class="sr">` + textos.RevisionTroncoMdQuitar.T(ctx) + `</span>` + esc(l) + `</span>` + "\n")
	}
	if len(nl) == 0 {
		gone := textos.RevisionTroncoMdLineaBorrada.T(ctx)
		if len(old) > 1 {
			gone = textos.RevisionTroncoMdLineasBorradas.T(ctx)
		}
		_, _ = w.WriteString(`<span class="sg-lin sg-nada"><span class="sg-signo" aria-hidden="true"></span>` + gone + `</span>` + "\n")
	}
	for _, l := range nl {
		_, _ = w.WriteString(`<span class="sg-lin sg-add"><span class="sg-signo" aria-hidden="true">+</span><span class="sr">` + textos.RevisionTroncoMdPoner.T(ctx) + `</span>` + esc(l) + `</span>` + "\n")
	}
	_, _ = w.WriteString("</code></pre>")
	if s.Blocked != "" {
		_, _ = w.WriteString(`<p class="sugerencia-pie">` + esc(s.Blocked) + `</p>`)
	} else if s.Apply != "" && s.Note != "" {
		_, _ = w.WriteString(`<p class="sugerencia-pie">` + esc(s.Note) + `</p>`)
	}
	_, _ = w.WriteString("</figure>\n")
}
