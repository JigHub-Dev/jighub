// Package md convierte markdown (el README de un proyecto, las notas de un cambio) en HTML seguro.
//
// El HTML crudo no llega a la salida: se reduce a su texto (crudo.go), salvo lo permitido en un README, que pinta el proceso
// aparte (html.go). goldmark sin la opción `unsafe` filtra además los
// enlaces javascript:, vbscript: y data:, así que el resultado puede ir tal cual dentro de una página.
package md

import (
	"strconv"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var engine = goldmark.New(
	goldmark.WithExtensions(extension.GFM, noRawHTML{}),
	goldmark.WithParserOptions(parser.WithAutoHeadingID(), parser.WithASTTransformers(util.Prioritized(demoteHeadings{}, 50))),
	goldmark.WithRendererOptions(html.WithHardWraps()),
)

// demoteHeadings baja un nivel los encabezados del markdown (# pasa a h2, ## a h3; h6 se queda): la página ya tiene su h1 y el
// contenido de la gente cuelga de él, como pide WCAG 1.3.1 (estructura) y 2.4.6 (encabezados que describen). El contenido va bajo un
// h2 de la página, así que si su encabezado más alto queda por debajo de h3 (los formularios de issue escriben `###`) se sube
// todo lo necesario para no saltar niveles, sin romper la jerarquía entre ellos.
type demoteHeadings struct{}

func (demoteHeadings) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	var heads []*ast.Heading
	top := 6
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.Heading); ok && entering {
			h.Level = min(h.Level+1, 6)
			top = min(top, h.Level)
			heads = append(heads, h)
		}
		return ast.WalkContinue, nil
	})
	if up := top - 3; up > 0 {
		for _, h := range heads {
			h.Level -= up
		}
	}
}

// ids genera ids de encabezado que conservan las letras con tilde sin el acento («Título» → «titulo»), únicos por documento.
type ids struct {
	prefix string
	used   map[string]int
}

func (i *ids) Generate(value []byte, _ ast.NodeKind) []byte {
	folded, _, _ := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC), string(value))
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(folded) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	id := b.String()
	id = strings.TrimRight(id[:min(len(id), maxID-len(i.prefix)-12)], "-")
	if id == "" {
		id = "seccion"
	}
	n := i.used[id]
	i.used[id] = n + 1
	if n > 0 {
		id += "-" + strconv.Itoa(n)
	}
	return []byte(i.prefix + id)
}

func (i *ids) Put(value []byte) {}

// renderHere es Render en este proceso (ver aparte.go).
func renderHere(src []byte) (string, error) {
	return bounded(src, "", func() (string, error) { return renderPlainMarkdown(src) })
}

func renderPlainMarkdown(src []byte) (string, error) {
	out, rest, err := convert(engine, src, "", func() parser.Context { return parser.NewContext(parser.WithIDs(&ids{used: map[string]int{}})) })
	if err != nil {
		return "", err
	}
	return finish(out) + rest, nil
}
