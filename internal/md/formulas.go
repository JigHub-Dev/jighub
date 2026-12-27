package md

import (
	"bytes"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/pintor"
)

// ---------- fórmulas: `$…$`, `$$…$$` y ```math ----------
//
// Las reglas de los delimitadores son las que evitan confundir un precio o una variable de shell con una fórmula:
// el `$` que abre no va pegado detrás de una letra o un número y no lo sigue un espacio; el que cierra no lleva un espacio
// delante ni una letra o un número detrás; una fórmula en línea no cruza de renglón ni contiene comillas invertidas, y el
// primer `$` sin escapar que no pueda cerrar descarta el intento. `\$` es un signo de dólar.

var (
	kindMath      = ast.NewNodeKind("JighubMath")
	kindMathBlock = ast.NewNodeKind("JighubMathBlock")
)

type mathNode struct {
	ast.BaseInline
	tex     string
	display bool // `$$…$$` dentro de un párrafo
}

func (n *mathNode) Kind() ast.NodeKind         { return kindMath }
func (n *mathNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

func (n *mathNode) source() string {
	if n.display {
		return "$$" + n.tex + "$$"
	}
	return "$" + n.tex + "$"
}

type mathBlockNode struct{ ast.BaseBlock }

func (n *mathBlockNode) Kind() ast.NodeKind         { return kindMathBlock }
func (n *mathBlockNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }
func (n *mathBlockNode) IsRaw() bool                { return true }

type mathParser struct{}

func (mathParser) Trigger() []byte { return []byte{'$'} }

func isBlank(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func (mathParser) Parse(_ ast.Node, block text.Reader, _ parser.Context) ast.Node {
	line, _ := block.PeekLine()
	tex, display, width := inlineMath(line, block.PrecendingCharacter())
	if width == 0 {
		return nil
	}
	block.Advance(width)
	return &mathNode{tex: tex, display: display}
}

// inlineMath es la regla de una fórmula dentro de un renglón, la misma para el analizador y para saber si un texto lleva
// alguna (mayHaveFormulas). line empieza en un `$`; before es lo que tiene delante. Como en GitHub: tras el `$` que abre no
// hay espacio, antes del que cierra tampoco, y después del que cierra no sigue letra ni número. width es lo que ocupa; 0 si
// ahí no hay fórmula.
func inlineMath(line []byte, before rune) (tex string, display bool, width int) {
	line = bytes.TrimRight(line, "\r\n")
	n := 1
	if len(line) > 1 && line[1] == '$' {
		n = 2
	}
	if len(line) <= n || line[n] == '$' || (n == 1 && isBlank(line[n])) {
		return "", false, 0
	}
	if before == '$' || before == '\\' || isWordRune(before) {
		return "", false, 0
	}
	for j := n; j < len(line) && j-n <= maxTex; j++ {
		switch line[j] {
		case '\\':
			j++
		case '`':
			return "", false, 0
		case '$':
			if n == 2 {
				tex = strings.TrimSpace(string(line[n:j]))
				if j+1 >= len(line) || line[j+1] != '$' || tex == "" {
					return "", false, 0
				}
				return tex, true, j + 2
			}
			if isBlank(line[j-1]) {
				return "", false, 0
			}
			if j+1 < len(line) {
				if r, _ := utf8.DecodeRune(line[j+1:]); r == '$' || isWordRune(r) {
					return "", false, 0
				}
			}
			return string(line[1:j]), false, j + 1
		}
	}
	return "", false, 0
}

// mathBlockParser reconoce un bloque entre dos renglones `$$`. Sin el renglón que lo cierra no abre nada: un `$$` suelto
// no se come el resto del documento.
type mathBlockParser struct{}

func (mathBlockParser) Trigger() []byte { return []byte{'$'} }

func isFence(line []byte) bool { return string(bytes.TrimSpace(line)) == "$$" }

func closesLater(rest []byte) bool {
	rest = rest[:min(len(rest), maxTex+1024)]
	for len(rest) > 0 {
		line, tail, _ := bytes.Cut(rest, []byte{'\n'})
		if isFence(bytes.TrimLeft(line, " \t>")) {
			return true
		}
		rest = tail
	}
	return false
}

func (mathBlockParser) Open(_ ast.Node, reader text.Reader, _ parser.Context) (ast.Node, parser.State) {
	line, seg := reader.PeekLine()
	if !isFence(line) || !closesLater(reader.Source()[seg.Stop:]) {
		return nil, parser.NoChildren
	}
	reader.AdvanceToEOL()
	return &mathBlockNode{}, parser.NoChildren
}

func (mathBlockParser) Continue(node ast.Node, reader text.Reader, _ parser.Context) parser.State {
	line, seg := reader.PeekLine()
	if isFence(line) {
		reader.AdvanceToEOL()
		return parser.Close
	}
	node.Lines().Append(seg)
	reader.AdvanceToEOL()
	return parser.Continue | parser.NoChildren
}

func (mathBlockParser) Close(ast.Node, text.Reader, parser.Context) {}
func (mathBlockParser) CanInterruptParagraph() bool                 { return true }
func (mathBlockParser) CanAcceptIndentedLine() bool                 { return false }

// ---------- render ----------

// Topes de un documento: con más fórmulas que estas, las siguientes salen como texto. maxTexTime es de procesador
// (formulas_cpu.go), así que las esperas no gastan de él; texTimeout sí es de reloj. Dentro del pintor no pasa de la mitad de
// lo que puede gastar la pintada (texTime), así el resto del documento cabe en la otra. Lo que falte por tiempo no se guarda
// como definitivo (errLate): otra vez puede salir.
const (
	maxFormulas   = 400
	maxFormulaTex = 48 << 10
	maxTexTime    = time.Second
)

func texTime() time.Duration { return min(maxTexTime, pintor.CPULimit()/2) }

// mathState son las fórmulas de un documento que se está pintando.
type mathState struct {
	off bool // sin MathML (feeds): el texto tal cual

	count, size int
	spent       time.Duration
	late        bool // alguna no salió por tiempo
	cut         bool // no se dibujan: a la visita que lo pide no le caben (mathCut)
}

var keyMath = parser.NewContextKey()

const docMath = "jighub.formulas"

// mathTransformer pasa al documento el estado que trae el contexto, donde los renderizadores sí llegan.
type mathTransformer struct{}

func (mathTransformer) Transform(doc *ast.Document, _ text.Reader, pc parser.Context) {
	if st, ok := pc.Get(keyMath).(*mathState); ok {
		doc.SetAttributeString(docMath, st)
	}
}

func mathStateOf(n ast.Node) *mathState {
	doc := n.OwnerDocument()
	if doc == nil {
		return &mathState{}
	}
	if v, ok := doc.AttributeString(docMath); ok {
		if st, ok := v.(*mathState); ok {
			return st
		}
	}
	st := &mathState{}
	doc.SetAttributeString(docMath, st)
	return st
}

// html devuelve lo que se escribe en lugar de la fórmula; "" si no se puede dibujar.
func (st *mathState) html(tex string, display bool) string {
	if st.off || st.count >= maxFormulas || st.size+len(tex) > maxFormulaTex {
		return ""
	}
	if mathCut() {
		st.cut = true
		return ""
	}
	if st.spent >= texTime() {
		st.late = true
		return ""
	}
	st.count++
	st.size += len(tex)
	var out string
	var late bool
	st.spent += processorTime(func() { out, late = texToMathML(tex, display) })
	st.late = st.late || late
	return out
}

// mathCut dice si esta pintada deja las fórmulas sin dibujar porque a la visita sin sesión que la pide no le caben.
var mathCut = pintor.MathOff

// mathUndrawn dice si a lo pintado de doc se le dejó alguna fórmula sin dibujar por eso.
func mathUndrawn(doc ast.Node) bool {
	v, _ := doc.AttributeString(docMath)
	st, ok := v.(*mathState)
	return ok && st.cut
}

// mathLate dice si a lo pintado de doc le faltó alguna fórmula por tiempo.
func mathLate(doc ast.Node) bool {
	v, _ := doc.AttributeString(docMath)
	st, ok := v.(*mathState)
	return ok && st.late
}

func renderMath(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*mathNode)
	st := mathStateOf(n)
	out := st.html(n.tex, n.display)
	grow(w, len(out))
	switch {
	case out != "" && n.display:
		_, _ = w.WriteString(`<span class="formula">` + out + `</span>`)
	case out != "": // en línea también va en una caja, que no deja pintar fuera (formulas.css)
		_, _ = w.WriteString(`<span class="formula-linea">` + out + `</span>`)
	case st.off || st.cut:
		_, _ = w.Write(util.EscapeHTML([]byte(n.source())))
	default:
		_, _ = w.WriteString(`<span class="formula-fallo" title="No se pudo dibujar esta fórmula">` + string(util.EscapeHTML([]byte(n.source()))) + `</span>`) // idioma: no: se traduce al pintar (EnIdioma)
	}
	return ast.WalkContinue, nil
}

// writeMathBlock pinta una fórmula en bloque; false si no se puede y quien llama debe mostrar su texto.
func writeMathBlock(w util.BufWriter, n ast.Node, tex string) bool {
	out := mathStateOf(n).html(strings.TrimSpace(tex), true)
	if out == "" {
		return false
	}
	grow(w, len(out))
	_, _ = w.WriteString(`<div class="formula">` + out + "</div>\n")
	return true
}

func renderMathBlock(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	body := codeText(n, src)
	if !writeMathBlock(w, n, string(body)) {
		_, _ = w.WriteString(`<pre tabindex="0"><code class="language-math">` + string(util.EscapeHTML(body)) + "</code></pre>\n")
	}
	return ast.WalkSkipChildren, nil
}

// mathParsers son los analizadores de fórmulas que comparten el motor de los README y el de las conversaciones.
func mathParsers() parser.Option {
	return parser.WithBlockParsers(util.Prioritized(mathBlockParser{}, 660))
}

func mathInlineParsers() parser.Option {
	return parser.WithInlineParsers(util.Prioritized(mathParser{}, 150))
}
