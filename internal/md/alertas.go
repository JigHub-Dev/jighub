package md

import (
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/web/static"
)

// alertKind describe un tipo de alerta de GitHub: su clase, su título en español y su icono del sprite.
type alertKind struct{ class, title, icon string }

var alertKinds = map[string]alertKind{
	"NOTE":      {"nota", "Nota", "info"},                               // idioma: no: se traduce al pintar (EnIdioma)
	"TIP":       {"consejo", "Consejo", "lightbulb"},                    // idioma: no: se traduce al pintar (EnIdioma)
	"IMPORTANT": {"importante", "Importante", "message-square-warning"}, // idioma: no: se traduce al pintar (EnIdioma)
	"WARNING":   {"aviso", "Aviso", "triangle-alert"},                   // idioma: no: se traduce al pintar (EnIdioma)
	"CAUTION":   {"precaucion", "Precaución", "octagon-alert"},          // idioma: no: se traduce al pintar (EnIdioma)
}

var kindAlert = ast.NewNodeKind("JighubAlert")

// alertNode es un `> [!NOTE]` ya reconocido: un bloque con título e icono que contiene el resto de la cita.
type alertNode struct {
	ast.BaseBlock
	kind alertKind
}

func (n *alertNode) Kind() ast.NodeKind         { return kindAlert }
func (n *alertNode) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

type alertTransformer struct{}

func (alertTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()
	var quotes []*ast.Blockquote
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if bq, ok := n.(*ast.Blockquote); ok && entering {
			quotes = append(quotes, bq)
		}
		return ast.WalkContinue, nil
	})
	for _, bq := range quotes {
		p, ok := bq.FirstChild().(*ast.Paragraph)
		if !ok || p.Lines().Len() == 0 {
			continue
		}
		first := p.Lines().At(0)
		line := strings.TrimSpace(string(first.Value(src)))
		if len(line) < 5 || !strings.HasPrefix(line, "[!") || !strings.HasSuffix(line, "]") {
			continue
		}
		k, ok := alertKinds[strings.ToUpper(line[2:len(line)-1])]
		if !ok {
			continue
		}
		// Fuera la línea del marcador: los nodos del párrafo hasta el primer salto de línea.
		for c := p.FirstChild(); c != nil; {
			next := c.NextSibling()
			t, isText := c.(*ast.Text)
			end := isText && (t.SoftLineBreak() || t.HardLineBreak())
			p.RemoveChild(p, c)
			if end {
				break
			}
			c = next
		}
		if !p.HasChildren() {
			bq.RemoveChild(bq, p)
		}
		a := &alertNode{kind: k}
		for c := bq.FirstChild(); c != nil; {
			next := c.NextSibling()
			bq.RemoveChild(bq, c)
			a.AppendChild(a, c)
			c = next
		}
		bq.Parent().ReplaceChild(bq.Parent(), bq, a)
	}
}

func renderAlert(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	a := n.(*alertNode)
	if !entering {
		_, _ = w.WriteString("</div>\n")
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString(`<div class="alerta alerta-` + a.kind.class + `" role="note"><p class="alerta-titulo"><svg class="i" aria-hidden="true" focusable="false"><use href="` +
		escAttr(static.URL("iconos.svg")) + `#` + a.kind.icon + `"></use></svg><span>` + a.kind.title + `</span></p>` + "\n")
	return ast.WalkContinue, nil
}
