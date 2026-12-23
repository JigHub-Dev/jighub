package md

// Qué hay en una página de una wiki de fuera (GitHub, GitLab, Gitea) que quien la importa puede querer reescribir: destinos
// de enlaces e imágenes, etiquetas <img> y `[[…]]`. Aquí solo se localiza; qué se pone en su lugar lo decide internal/migrate.
// Nada de lo que está dentro de código, fórmulas o comentarios sale.

import (
	"bytes"
	"context"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"golang.org/x/net/html"

	"jighub/internal/pintor"
)

// Clases de WikiRef.
const (
	WikiRefDest     = iota + 1 // el destino de `](…)` o de una definición `[x]: …`; el tramo es solo el destino
	WikiRefImg                 // una etiqueta <img> entera
	WikiRefBrackets            // un `[[…]]` entero; Text es lo de dentro
)

// WikiRef es el tramo [Start,End) del texto.
type WikiRef struct {
	Start, End int
	Kind       int
	Text       string // el destino, el `src` o lo que va entre los corchetes
	Image      bool   // destino de `![…](…)`: la página no enlaza, enseña
	Alt        string // el `alt` de un <img>
	// Before y After son lo que hay que poner alrededor de lo que sustituya a un <img> que está dentro de un bloque de HTML,
	// para que el markdown que entra en su lugar se pinte como tal.
	Before, After string
}

// WikiRefs localiza lo reescribible de src, por orden y sin solaparse. Lo que pasa de los topes de pintado no se lee.
func WikiRefs(ctx context.Context, src string) ([]WikiRef, error) {
	if !strings.ContainsAny(src, "[<") || tooCostly([]byte(src)) {
		return nil, nil
	}
	return ask(ctx, "md.wikirefs", []byte(src), env(), func() ([]WikiRef, error) { return wikiRefsHere(src) })
}

func init() {
	pintor.Register("md.wikirefs", func(src []byte, e Env) ([]WikiRef, error) { e.apply(); return wikiRefsHere(string(src)) })
}

var (
	wikiImgTag   = regexp.MustCompile(`(?i)<img(?:\s+[^\s"'=<>\x60/]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'=<>\x60]+))?)*\s*/?>`)
	wikiRefDef   = regexp.MustCompile(`(?m)^(?:[ \t]*>)*[ \t]{0,3}\[(?:[^\]\[\\\n^]|\\.)(?:[^\]\[\\\n]|\\.)*\]:[ \t]*(<[^<>\n]*>|[^\s<]\S*)`)
	wikiBrackets = regexp.MustCompile(`\[\[([^\[\]\n]{1,300})\]\]`)
)

type htmlSpan struct{ start, stop int }

func wikiRefsHere(src string) ([]WikiRef, error) {
	b := []byte(src)
	var doc ast.Node
	shown := 0
	if read, err := study(b, func() {
		doc, shown = parseCapped(rich.Parser(), b, func() parser.Context { return parser.NewContext() })
	}); !read {
		return nil, err
	}
	b = b[:shown]
	skip := make([]bool, len(b)) // código, fórmulas y comentarios: no se toca
	mask := func(from, to int) {
		for i := max(from, 0); i < min(to, len(skip)); i++ {
			skip[i] = true
		}
	}
	lines := func(l *text.Segments) {
		for i := range l.Len() {
			s := l.At(i)
			mask(s.Start, s.Stop)
		}
	}
	var blocks []htmlSpan
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch x := n.(type) {
		case *ast.FencedCodeBlock, *ast.CodeBlock, *mathBlockNode:
			lines(x.Lines())
		case *ast.CodeSpan:
			first, ok1 := x.FirstChild().(*ast.Text)
			last, ok2 := x.LastChild().(*ast.Text)
			if ok1 && ok2 {
				mask(first.Segment.Start, last.Segment.Stop)
			}
		case *ast.RawHTML:
			if x.Segments.Len() > 0 {
				if s := x.Segments.At(0); bytes.HasPrefix(s.Value(b), []byte("<!--")) {
					lines(x.Segments)
				}
			}
		case *ast.HTMLBlock:
			if x.HTMLBlockType == ast.HTMLBlockType1 || x.HTMLBlockType == ast.HTMLBlockType2 {
				lines(x.Lines())
				if x.HasClosure() {
					mask(x.ClosureLine.Start, x.ClosureLine.Stop)
				}
			} else if l := x.Lines(); l.Len() > 0 {
				stop := l.At(l.Len() - 1).Stop
				if x.HasClosure() {
					stop = x.ClosureLine.Stop
				}
				blocks = append(blocks, htmlSpan{l.At(0).Start, stop})
			}
		}
		return ast.WalkContinue, nil
	})
	for i := 0; i < len(b); i++ {
		if b[i] != '$' || skip[i] {
			continue
		}
		end := len(b)
		if j := bytes.IndexByte(b[i:], '\n'); j >= 0 {
			end = i + j
		}
		before, _ := utf8.DecodeLastRune(b[:i])
		if _, _, w := inlineMath(b[i:end], before); w > 0 {
			mask(i, i+w)
			i += w - 1
		}
	}

	var out []WikiRef
	// `](destino)`: enlaces e imágenes, también anidados.
	images := imageBrackets(b)
	for i := 0; i+2 < len(b); i++ {
		if b[i] != ']' || b[i+1] != '(' || skip[i] || escaped(b, i) {
			continue
		}
		if from, to := destination(b, i+2); to > from {
			out = append(out, WikiRef{Start: from, End: to, Kind: WikiRefDest, Text: src[from:to], Image: images[i]})
		}
	}
	for _, m := range wikiRefDef.FindAllSubmatchIndex(b, -1) {
		from, to := m[2], m[3]
		if skip[from] {
			continue
		}
		if b[from] == '<' {
			from, to = from+1, to-1
		}
		if to > from {
			out = append(out, WikiRef{Start: from, End: to, Kind: WikiRefDest, Text: src[from:to]})
		}
	}
	for _, m := range wikiImgTag.FindAllIndex(b, -1) {
		if skip[m[0]] || escaped(b, m[0]) {
			continue
		}
		r := WikiRef{Start: m[0], End: m[1], Kind: WikiRefImg}
		z := html.NewTokenizer(strings.NewReader(src[m[0]:m[1]]))
		if tt := z.Next(); tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		for _, more := z.TagName(); more; {
			var k, v []byte
			k, v, more = z.TagAttr()
			switch string(k) {
			case "src":
				r.Text = string(v)
			case "alt":
				r.Alt = string(v)
			}
		}
		for _, h := range blocks {
			if m[0] < h.start || m[1] > h.stop {
				continue
			}
			// El prefijo de la línea (citas y sangría de lista) se repite en las que se añaden.
			line := strings.LastIndexByte(src[:h.start], '\n') + 1
			prefix := strings.Map(func(c rune) rune {
				if c == '>' || c == '\t' {
					return c
				}
				return ' '
			}, src[line:h.start])
			gap := "\n" + prefix + "\n" + prefix
			if strings.TrimSpace(src[h.start:m[0]]) != "" {
				r.Before = gap
			}
			if strings.TrimSpace(src[m[1]:h.stop]) != "" {
				r.After = gap
			}
			break
		}
		out = append(out, r)
	}
	for _, m := range wikiBrackets.FindAllSubmatchIndex(b, -1) {
		from, to := m[0], m[1]
		// `'[[x]]` es como se escribe sin enlazar; `[[1]](url)` es un enlace corriente.
		if skip[from] || escaped(b, from) || from > 0 && b[from-1] == '\'' || to < len(b) && (b[to] == '(' || b[to] == '[' || b[to] == ':') {
			continue
		}
		out = append(out, WikiRef{Start: from, End: to, Kind: WikiRefBrackets, Text: src[m[2]:m[3]]})
	}
	slices.SortStableFunc(out, func(a, z WikiRef) int { return a.Start - z.Start })
	end := 0
	return slices.DeleteFunc(out, func(r WikiRef) bool {
		if r.Start < end {
			return true
		}
		end = r.End
		return false
	}), nil
}

// imageBrackets son los `]` que cierran el texto de una imagen: su `[` lleva un `!` delante. Se emparejan de una pasada: buscar
// hacia atrás desde cada `](` cuesta el cuadrado del documento.
func imageBrackets(b []byte) map[int]bool {
	out := map[int]bool{}
	var open []int
	slashes := 0
	for i, c := range b {
		if c == '\\' {
			slashes++
			continue
		}
		plain := slashes%2 == 0
		slashes = 0
		switch {
		case plain && c == '[':
			open = append(open, i)
		case plain && c == ']' && len(open) > 0:
			at := open[len(open)-1]
			open = open[:len(open)-1]
			if at > 0 && b[at-1] == '!' && !escaped(b, at-1) {
				out[i] = true
			}
		}
	}
	return out
}

// escaped dice si el byte i va detrás de un número impar de barras invertidas.
func escaped(b []byte, i int) bool {
	n := 0
	for i-n > 0 && b[i-n-1] == '\\' {
		n++
	}
	return n%2 == 1
}

// destination es el tramo del destino de un enlace que empieza en b[i], justo detrás de `](`; to <= from si no hay.
func destination(b []byte, i int) (from, to int) {
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n') {
		i++
	}
	if i >= len(b) {
		return 0, 0
	}
	if b[i] == '<' {
		for j := i + 1; j < len(b) && b[j] != '\n'; j++ {
			if b[j] == '>' {
				return i + 1, j
			}
		}
		return 0, 0
	}
	depth := 0
	for j := i; j < len(b); j++ {
		switch c := b[j]; {
		case c <= ' ':
			return i, j
		case c == '\\':
			j++
		case c == '(':
			depth++
			if depth > 8 {
				return 0, 0
			}
		case c == ')':
			if depth == 0 {
				return i, j
			}
			depth--
		}
	}
	return 0, 0
}
