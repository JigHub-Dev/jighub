package md

// Fuera de un README pintado en el proceso aparte (html.go), el HTML escrito por una persona no se enseña ni se analiza como
// árbol. Se recorre con el tokenizador, en una pasada: las
// etiquetas se quitan, su texto sale escapado, `<script>` y `<style>` se van con lo de dentro y los comentarios desaparecen.
// Solo quedan dos equivalentes de markdown: `<br>` (salto de línea) e `<img>` (imagen, con su `src` y su `alt`).

import (
	"bytes"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"golang.org/x/net/html"
)

// bigTag es el tamaño de una etiqueta a partir del cual el recorrido sigue con un tokenizador nuevo: el tokenizador guarda los
// nombres de atributo en un mapa que vacía en cada etiqueta, y vaciar uno que creció con 60 000 cuesta eso cada vez.
const bigTag = 512

// rawTextElement son los elementos cuyo contenido el tokenizador lee como texto.
var rawTextElement = map[string]bool{"iframe": true, "noembed": true, "noframes": true, "noscript": true, "plaintext": true,
	"script": true, "style": true, "textarea": true, "title": true, "xmp": true}

// EachHTMLToken recorre un fragmento de HTML ajeno sin construir árbol. name es el de las etiquetas, en minúsculas; los
// atributos se leen de z dentro de f.
func EachHTMLToken(src []byte, f func(tt html.TokenType, name string, z *html.Tokenizer)) {
	inside := ""
	for len(src) > 0 {
		z := html.NewTokenizerFragment(bytes.NewReader(src), inside)
		used, restart := 0, false
		for !restart {
			tt := z.Next()
			if tt == html.ErrorToken {
				return
			}
			size := len(z.Raw())
			used += size
			name := ""
			if tt == html.StartTagToken || tt == html.SelfClosingTagToken || tt == html.EndTagToken {
				b, _ := z.TagName()
				name = string(b)
				if size > bigTag {
					restart, inside = true, ""
					if tt == html.StartTagToken && rawTextElement[name] {
						inside = name
					}
				}
			}
			f(tt, name, z)
		}
		src = src[used:]
	}
}

// inlineElement son las etiquetas que al quitarse no separan palabras («<b>H</b>ola»).
var inlineElement = map[string]bool{"a": true, "abbr": true, "b": true, "big": true, "cite": true, "code": true, "del": true,
	"em": true, "font": true, "i": true, "ins": true, "kbd": true, "mark": true, "q": true, "s": true, "samp": true, "small": true,
	"span": true, "strong": true, "sub": true, "sup": true, "tt": true, "u": true, "var": true}

// writeRawHTML escribe lo que queda de un trozo de HTML. En un bloque lo que haya va en un párrafo.
func writeRawHTML(w util.BufWriter, src []byte, res *resolver, block bool) {
	opened, newline, hidden := false, false, ""
	open := func() {
		if block && !opened {
			_, _ = w.WriteString("<p>")
		} else if newline {
			_ = w.WriteByte('\n')
		}
		opened, newline = true, false
	}
	EachHTMLToken(src, func(tt html.TokenType, name string, z *html.Tokenizer) {
		if hidden != "" {
			if tt == html.EndTagToken && name == hidden {
				hidden = ""
			}
			return
		}
		switch tt {
		case html.TextToken:
			t := z.Text()
			if len(bytes.TrimSpace(t)) == 0 {
				newline = newline || (opened && len(t) > 0)
				return
			}
			open()
			_, _ = w.WriteString(html.EscapeString(string(t)))
			return
		case html.StartTagToken, html.SelfClosingTagToken:
			switch name {
			case "script", "style":
				hidden = name
				return
			case "br":
				open()
				_, _ = w.WriteString("<br>")
				return
			case "img":
				var src, alt string
				for more := true; more; {
					var k, v []byte
					k, v, more = z.TagAttr()
					switch string(k) {
					case "src":
						src = string(v)
					case "alt":
						alt = string(v)
					}
				}
				if u := res.image(src); u != "" {
					open()
					_, _ = w.WriteString(`<img src="` + html.EscapeString(u) + `" alt="` + html.EscapeString(alt) + `" loading="lazy" decoding="async">`)
				}
				return
			}
		case html.EndTagToken:
		default:
			return // comentarios, doctype
		}
		if !inlineElement[name] {
			newline = opened
		}
	})
	if block && opened {
		_, _ = w.WriteString("</p>\n")
	}
}

// docResolver es el atributo del documento con las direcciones base para los `<img>` del HTML.
const docResolver = "jighub.direcciones"

var keyHTMLOpts = parser.NewContextKey()

// rawTransformer pasa al documento las direcciones base y quita, dentro de un párrafo, lo que va entre `<script>` o `<style>`
// y su cierre (cada etiqueta es un nodo suelto y el texto de en medio, texto corriente).
type rawTransformer struct{}

func rawBytes(segs *text.Segments, src []byte) []byte {
	var b []byte
	for i := 0; i < segs.Len(); i++ {
		s := segs.At(i)
		b = append(b, s.Value(src)...)
	}
	return b
}

// tagIs dice si un nodo de HTML en línea es la etiqueta `<name` o, con name «/…», su cierre.
func tagIs(n ast.Node, src []byte, name string) bool {
	r, ok := n.(*ast.RawHTML)
	if !ok || r.Segments.Len() == 0 {
		return false
	}
	first := r.Segments.At(0)
	s := first.Value(src)
	if len(s) < len(name)+1 || s[0] != '<' || !strings.EqualFold(string(s[1:len(name)+1]), name) {
		return false
	}
	return len(s) == len(name)+1 || strings.IndexByte(" \t\r\n/>", s[len(name)+1]) >= 0
}

func (rawTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	o, _ := pc.Get(keyHTMLOpts).(HTMLOptions)
	user, _ := pc.Get(keyUserHTML).(*userHTML)
	doc.SetAttributeString(docResolver, &resolver{o: o, user: user})
	src := reader.Source()
	var opens []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering && (tagIs(n, src, "script") || tagIs(n, src, "style")) {
			opens = append(opens, n)
		}
		return ast.WalkContinue, nil
	})
	for _, n := range opens {
		parent := n.Parent()
		if parent == nil {
			continue // ya se fue con el anterior
		}
		end := "/style"
		if tagIs(n, src, "script") {
			end = "/script"
		}
		for c := n.NextSibling(); c != nil; {
			next, closes := c.NextSibling(), tagIs(c, src, end)
			parent.RemoveChild(parent, c)
			if closes {
				break
			}
			c = next
		}
	}
}

type rawRenderer struct{}

func (rawRenderer) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(ast.KindRawHTML, renderRawInline)
	r.Register(ast.KindHTMLBlock, renderRawBlock)
}

func resolverOf(n ast.Node) *resolver {
	if doc := n.OwnerDocument(); doc != nil {
		if v, ok := doc.AttributeString(docResolver); ok {
			if r, ok := v.(*resolver); ok {
				return r
			}
		}
	}
	return &resolver{}
}

func renderRawInline(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		writeHTMLNode(w, rawBytes(n.(*ast.RawHTML).Segments, src), resolverOf(n), false)
	}
	return ast.WalkSkipChildren, nil
}

func renderRawBlock(w util.BufWriter, src []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	b := n.(*ast.HTMLBlock)
	raw := rawBytes(b.Lines(), src)
	if b.HasClosure() {
		raw = append(raw, b.ClosureLine.Value(src)...)
	}
	writeHTMLNode(w, raw, resolverOf(n), true)
	return ast.WalkContinue, nil
}

// writeHTMLNode escribe un trozo de HTML de la persona: lo permitido, en un README del pintor; si no, su texto.
func writeHTMLNode(w util.BufWriter, raw []byte, res *resolver, block bool) {
	if res.user != nil {
		writeUserHTML(w, raw, res)
		return
	}
	writeRawHTML(w, raw, res, block)
}

// noRawHTML es lo que lleva todo motor cuya salida se enseña: los topes y el HTML reducido a texto.
type noRawHTML struct{}

func (noRawHTML) Extend(m goldmark.Markdown) {
	Limits.Extend(m)
	m.Parser().AddOptions(parser.WithASTTransformers(util.Prioritized(rawTransformer{}, 1)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(rawRenderer{}, 300)))
}
