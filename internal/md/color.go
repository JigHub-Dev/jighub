package md

// En las conversaciones, un código en línea que es solo un color (`#0969da`, `rgb(9, 105, 218)`, `hsl(212, 92%, 45%)`) lleva al
// lado una muestra, como en GitHub. Es un SVG con «fill»: la CSP no deja estilos en línea y así no hacen falta.

import (
	"regexp"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

const (
	maxColorText  = 32
	maxColorChips = 200
)

var reColor = regexp.MustCompile(`^(#[0-9a-fA-F]{6}|rgb\( *\d{1,3} *, *\d{1,3} *, *\d{1,3} *\)|hsl\( *\d{1,3} *, *\d{1,3}% *, *\d{1,3}% *\))$`)

var kindColorChip = ast.NewNodeKind("ColorChip")

type colorChip struct {
	ast.BaseInline
	value string
}

func (*colorChip) Kind() ast.NodeKind           { return kindColorChip }
func (n *colorChip) Dump(src []byte, level int) { ast.DumpHelper(n, src, level, nil, nil) }

type colorTransformer struct{}

func (colorTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()
	var spans []ast.Node
	var values []string
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering || n.Kind() != ast.KindCodeSpan || len(spans) >= maxColorChips {
			return ast.WalkContinue, nil
		}
		var b strings.Builder
		for c := n.FirstChild(); c != nil && b.Len() <= maxColorText; c = c.NextSibling() {
			t, ok := c.(*ast.Text)
			if !ok {
				return ast.WalkSkipChildren, nil
			}
			b.Write(t.Segment.Value(src))
		}
		if v := b.String(); len(v) <= maxColorText && reColor.MatchString(v) {
			spans, values = append(spans, n), append(values, v)
		}
		return ast.WalkSkipChildren, nil
	})
	for i, n := range spans {
		n.Parent().InsertAfter(n.Parent(), n, &colorChip{value: values[i]})
	}
}

type colorRenderer struct{}

func (colorRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindColorChip, func(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			_, _ = w.WriteString(`<svg class="md-color" width="10" height="10" aria-hidden="true"><rect width="10" height="10" fill="` +
				escAttr(n.(*colorChip).value) + `"/></svg>`)
		}
		return ast.WalkContinue, nil
	})
}
