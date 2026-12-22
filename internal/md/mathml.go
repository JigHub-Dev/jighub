package md

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Aquí el único HTML que se analiza como árbol es el que genera el convertidor de fórmulas (de a lo sumo maxTex bytes de TeX
// por fórmula), nunca el que escribe una persona.

func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

func set(el *html.Node, k, v string) { el.Attr = append(el.Attr, html.Attribute{Key: k, Val: v}) }

// ---------- MathML de las fórmulas ----------

// El único <math> que llega a una página es el que genera el convertidor de fórmulas, y aun así se reconstruye nodo a nodo:
// sin `href`, `style`, `id`, `on*`, `maction`, `annotation-xml` ni ningún elemento de HTML o SVG. Un elemento que no esté en
// la lista descarta la fórmula entera (se muestra su TeX), no solo ese trozo.
var mathElements = map[string]bool{
	"math": true, "semantics": true, "annotation": true, "mrow": true, "mi": true, "mn": true, "mo": true, "ms": true,
	"mtext": true, "mspace": true, "msqrt": true, "mroot": true, "mfrac": true, "msub": true, "msup": true, "msubsup": true,
	"munder": true, "mover": true, "munderover": true, "mmultiscripts": true, "mprescripts": true, "none": true,
	"mtable": true, "mtr": true, "mtd": true, "mstyle": true, "mpadded": true, "mphantom": true, "merror": true, "menclose": true,
}

var (
	mathBool   = regexp.MustCompile(`^(true|false)$`)
	mathLength = regexp.MustCompile(`^[+-]?([0-9]{1,4}(\.[0-9]{1,4})?|\.[0-9]{1,4})(em|ex|pt|px|%|width)?$`)
	mathColor  = regexp.MustCompile(`^(#[0-9a-fA-F]{3,8}|[a-zA-Z]{3,20})$`)
	mathWord   = regexp.MustCompile(`^[a-z][a-z -]{0,60}$`)
	mathLevel  = regexp.MustCompile(`^[+-]?[0-9]$`)
	mathClass  = regexp.MustCompile(`^((tml|wbk|chr|ff|jm)-[a-z0-9-]{1,24}|menclose|mathcal|mathscr|upstrike|downstrike|sout|circle-pad|textcircle|actuarial|phasor-bottom|phasor-angle|longdiv-top|longdiv-arc)$`)
)

var mathAttrs = map[string]*regexp.Regexp{
	"display": regexp.MustCompile(`^(block|inline)$`), "displaystyle": mathBool, "scriptlevel": mathLevel,
	"mathvariant": mathWord, "mathcolor": mathColor, "mathbackground": mathColor, "mathsize": mathLength,
	"width": mathLength, "height": mathLength, "depth": mathLength, "lspace": mathLength, "rspace": mathLength,
	"voffset": mathLength, "minsize": mathLength, "maxsize": mathLength, "linethickness": mathLength,
	"form": regexp.MustCompile(`^(prefix|infix|postfix)$`), "fence": mathBool, "stretchy": mathBool, "separator": mathBool,
	"symmetric": mathBool, "movablelimits": mathBool, "largeop": mathBool, "accent": mathBool, "accentunder": mathBool,
	"notation": mathWord, "columnalign": mathWord, "rowspacing": mathLength, "encoding": regexp.MustCompile(`^application/x-tex$`),
}

const (
	maxMathDepth = 100
	maxMathBytes = 256 << 10
)

// cleanMathML reconstruye la salida del convertidor con la lista de permitidos y le pone tex como texto alternativo. Los
// estilos en línea que escribe el convertidor (que la CSP no admite) se vuelven clases o atributos de MathML. "" si algo no
// está permitido.
func cleanMathML(src, tex string) string {
	if src == "" || len(src) > maxMathBytes {
		return ""
	}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(src), root)
	if err != nil || len(nodes) != 1 || nodes[0].Data != "math" || nodes[0].Namespace != "math" {
		return ""
	}
	out, ok := cleanMathNode(nodes[0], 0)
	if !ok {
		return ""
	}
	set(out, "alttext", tex)
	var b strings.Builder
	if err := html.Render(&b, out); err != nil {
		return ""
	}
	return b.String()
}

func cleanMathNode(n *html.Node, depth int) (*html.Node, bool) {
	if depth > maxMathDepth || n.Namespace != "math" || !mathElements[n.Data] {
		return nil, false
	}
	el := &html.Node{Type: html.ElementNode, Data: n.Data, Namespace: "math"}
	var classes, style []string
	for _, a := range n.Attr {
		switch {
		case a.Namespace != "":
		case a.Key == "class":
			for _, c := range strings.Fields(a.Val) {
				if mathClass.MatchString(c) {
					classes = append(classes, c)
				}
			}
		case a.Key == "style":
			style = strings.Split(a.Val, ";")
		default:
			if re := mathAttrs[a.Key]; re != nil && re.MatchString(a.Val) && (a.Key != "encoding" || n.Data == "annotation") {
				set(el, a.Key, a.Val)
			}
		}
	}
	for _, decl := range style {
		k, v, _ := strings.Cut(decl, ":")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		switch {
		case k == "color" && mathColor.MatchString(v) && v != "undefined":
			if _, ok := attr(el, "mathcolor"); !ok {
				set(el, "mathcolor", v)
			}
		default:
			if c := styleClass(n.Data, k, v); c != "" {
				classes = append(classes, c)
			}
		}
	}
	if len(classes) > 0 {
		set(el, "class", strings.Join(classes, " "))
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		switch {
		case c.Type == html.TextNode:
			el.AppendChild(&html.Node{Type: html.TextNode, Data: c.Data})
		case c.Type != html.ElementNode:
		case c.Data == "span" && c.FirstChild == nil: // el contador de ecuaciones de Temml: jighub no las numera
		default:
			child, ok := cleanMathNode(c, depth+1)
			if !ok {
				return nil, false
			}
			el.AppendChild(child)
		}
	}
	return el, true
}

// styleClass traduce a una clase de formulas.css las declaraciones de estilo que cambian cómo se lee la fórmula.
func styleClass(element, k, v string) string {
	zero := v == "0em" || v == "0pt" || v == "0"
	side := map[string]string{"padding-left": "l", "padding-right": "r", "border-left": "l", "border-right": "r", "border-top": "t", "border-bottom": "b"}[k]
	switch {
	case element == "mtd" && strings.HasPrefix(k, "padding-"):
		switch {
		case zero:
			return "jm-p" + side + "0"
		case v == "1em":
			return "jm-p" + side + "1"
		default:
			return "jm-p" + side + "a"
		}
	case element == "mtd" && strings.HasPrefix(k, "border-"):
		if strings.Contains(v, "dashed") {
			return "jm-d" + side
		}
		return "jm-b" + side
	case element == "mrow" && k == "border":
		return "jm-caja"
	case element == "mrow" && k == "padding":
		return "jm-pad"
	case k == "width" && v == "50%":
		return "jm-w50"
	case k == "width" && v == "100%":
		return "jm-w100"
	case k == "text-align" && v == "left":
		return "tml-left"
	}
	return ""
}
