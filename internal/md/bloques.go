package md

import (
	"strings"
	"time"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/highlight"
)

// byLanguage es una variable para que las pruebas puedan dejarlo sin hueco.
var byLanguage = highlight.ByLanguage

// ---------- desplegables: `:::details Título` … `:::` ----------

var kindDetails = ast.NewNodeKind("JighubDetails")

// detailsNode es un desplegable. Su contenido es markdown normal; no hay HTML crudo de por medio.
type detailsNode struct {
	ast.BaseBlock
	title  string
	closed bool
}

func (n *detailsNode) Kind() ast.NodeKind         { return kindDetails }
func (n *detailsNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

const maxDetailsTitle = 200

type detailsParser struct{}

func (detailsParser) Trigger() []byte { return []byte{':'} }

func (detailsParser) Open(_ ast.Node, reader text.Reader, _ parser.Context) (ast.Node, parser.State) {
	line, _ := reader.PeekLine()
	s := strings.TrimSpace(string(line))
	rest, ok := strings.CutPrefix(s, ":::details")
	if !ok || (rest != "" && rest[0] != ' ' && rest[0] != '\t') {
		return nil, parser.NoChildren
	}
	title := strings.Join(strings.Fields(rest), " ")
	if title == "" {
		title = "Detalles" // idioma: no: se traduce al pintar (EnIdioma)
	}
	if r := []rune(title); len(r) > maxDetailsTitle {
		title = string(r[:maxDetailsTitle-1]) + "…"
	}
	reader.AdvanceToEOL()
	return &detailsNode{title: title}, parser.HasChildren
}

func (detailsParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	line, _ := reader.PeekLine()
	if strings.TrimSpace(string(line)) != ":::" {
		return parser.Continue | parser.HasChildren
	}
	// Un `:::` cierra el desplegable más interno que siga abierto: si el último hijo es uno abierto, le toca a él.
	if inner, ok := node.LastChild().(*detailsNode); ok && !inner.closed {
		return parser.Continue | parser.HasChildren
	}
	reader.AdvanceToEOL()
	return parser.Close
}

func (detailsParser) Close(node ast.Node, _ text.Reader, _ parser.Context) {
	node.(*detailsNode).closed = true
}

func (detailsParser) CanInterruptParagraph() bool { return true }
func (detailsParser) CanAcceptIndentedLine() bool { return false }

func renderDetails(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString(`<details class="desplegable"><summary>` + escAttr(n.(*detailsNode).title) + `</summary><div class="desplegable-cuerpo">` + "\n")
	} else {
		_, _ = w.WriteString("</div></details>\n")
	}
	return ast.WalkContinue, nil
}

// ---------- bloques de código ----------

// langOf devuelve el lenguaje de un bloque con vallas: la primera palabra de la línea de información, solo con
// caracteres de un nombre de lenguaje.
func langOf(n *ast.FencedCodeBlock, src []byte) string {
	if n.Info == nil {
		return ""
	}
	return langName(n.Info.Segment.Value(src))
}

// langName es el lenguaje que dice lo escrito tras una valla; "" si no dice ninguno que se admita.
func langName(info []byte) string {
	f := strings.Fields(string(info))
	if len(f) == 0 {
		return ""
	}
	l := strings.ToLower(f[0])
	if len(l) > 30 {
		return ""
	}
	for i := 0; i < len(l); i++ {
		c := l[i]
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_' || c == '+' || c == '#' || c == '.') {
			return ""
		}
	}
	return l
}

func codeText(n ast.Node, src []byte) []byte {
	var b []byte
	for i := 0; i < n.Lines().Len(); i++ {
		l := n.Lines().At(i)
		b = append(b, l.Value(src)...)
	}
	return b
}

// renderFenced pinta un bloque con vallas. Con lenguaje conocido sale resaltado con las clases cortas de
// internal/highlight (los colores salen de los tokens, así que sirve en claro y oscuro). Un bloque `mermaid` sale como
// código con su etiqueta: es lo que se lee sin JavaScript, y la web lo cambia por el dibujo en un marco aislado
// (web/src/islands/diagrama.js). Un bloque `math` sale como fórmula.
func renderFenced(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	fb := n.(*ast.FencedCodeBlock)
	lang := langOf(fb, src)
	if lang == "suggestion" {
		if st := stateOf(n); st != nil && st.Suggest.usable() {
			if entering {
				writeSuggestion(w, st.Suggest, codeText(n, src), st.suggestions)
				st.suggestions++
				return ast.WalkSkipChildren, nil
			}
			return ast.WalkContinue, nil
		}
	}
	if lang == "math" {
		if entering && writeMathBlock(w, n, string(codeText(n, src))) {
			n.SetAttributeString(attrMathDone, true)
			return ast.WalkSkipChildren, nil
		}
		if _, done := n.AttributeString(attrMathDone); done {
			return ast.WalkContinue, nil
		}
	}
	if !entering {
		if _, done := n.AttributeString(attrPlanDone); done {
			return ast.WalkContinue, nil
		}
	}
	if entering && writePlan(w, n, lang, codeText(n, src)) {
		n.SetAttributeString(attrPlanDone, true)
		return ast.WalkSkipChildren, nil
	}
	if !entering {
		_, _ = w.WriteString("</code></pre>\n")
		if lang == "mermaid" {
			_, _ = w.WriteString("</figure>\n")
		}
		return ast.WalkContinue, nil
	}
	if lang == "mermaid" {
		_, _ = w.WriteString(`<figure class="diagrama"><figcaption class="diagrama-etiqueta">Diagrama (mermaid)</figcaption>`)
	}
	_, _ = w.WriteString("<pre><code")
	if lang != "" {
		_, _ = w.WriteString(` class="language-` + lang + `"`)
	}
	_ = w.WriteByte('>')
	body := codeText(n, src)
	if lang == "" || lang == "mermaid" {
		_, _ = w.Write(util.EscapeHTML(body))
		return ast.WalkSkipChildren, nil
	}
	// Resaltar tiene tope de tiempo por bloque y, además, por documento: agotado, los bloques que quedan salen sin colorear.
	doc := n.OwnerDocument()
	var spent time.Duration
	if v, ok := doc.AttributeString(attrHighlightSpent); ok {
		spent, _ = v.(time.Duration)
	}
	if spent >= maxHighlightTime {
		doc.SetAttributeString(attrSlow, true)
		_, _ = w.Write(util.EscapeHTML(body))
		return ast.WalkSkipChildren, nil
	}
	start := time.Now()
	res := byLanguage(lang, body)
	if res.Busy {
		doc.SetAttributeString(attrNoColor, true)
	}
	if res.Slow {
		doc.SetAttributeString(attrSlow, true)
	}
	doc.SetAttributeString(attrHighlightSpent, spent+time.Since(start))
	colored := strings.Join(res.Lines, "\n")
	grow(w, len(colored))
	_, _ = w.WriteString(colored)
	_ = w.WriteByte('\n')
	return ast.WalkSkipChildren, nil
}

const (
	attrHighlightSpent = "jighub.resaltado"
	attrNoColor        = "jighub.sin_color"  // algún bloque salió sin colorear por falta de hueco
	attrSlow           = "jighub.sin_tiempo" // y alguno, porque no dio tiempo
	maxHighlightTime   = 2 * time.Second
)

// attrMathDone marca un bloque ```math que ya salió como fórmula: al cerrarlo no hay <pre> que cerrar.
const attrMathDone = "jighub.formula"

// blockRenderer registra los renderizadores de los nodos que añade (y reemplaza) la conversación.
type blockRenderer struct{}

func (blockRenderer) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(kindDetails, renderDetails)
	r.Register(kindAlert, renderAlert)
	r.Register(kindEmoji, renderEmoji)
	r.Register(ast.KindFencedCodeBlock, renderFenced)
	r.Register(east.KindTaskCheckBox, renderTask)
	r.Register(kindMath, renderMath)
	r.Register(kindMathBlock, renderMathBlock)
}
