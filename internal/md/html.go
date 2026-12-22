package md

// El HTML escrito a mano en un README. Solo lo pinta el proceso aparte («jighub pintar», operación md.readme.html), con su
// memoria y su plazo: el proceso principal nunca lo analiza, tampoco como respaldo (allí queda su texto, crudo.go).
//
// Dos pasos:
//   1. Cada trozo de HTML de la persona se recorre con el tokenizador y se escribe de nuevo con una lista cerrada de etiquetas
//      y atributos: nada de lo que escribió se copia tal cual.
//   2. El documento entero (lo suyo entre lo del motor) se lee como lo haría un navegador y se vuelve a escribir, para que una
//      etiqueta sin pareja no salga de su contenedor. Ahí van los topes de anidado y, como segunda barrera, la comprobación de
//      que no queda nada ejecutable.
// Si algo pasa de un tope (pánico overLimit), el pintor lo recuerda por su contenido y el README sale sin su HTML.

import (
	"regexp"
	"slices"
	"strings"

	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/util"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"jighub/internal/pintor"
)

const (
	maxHTMLDepth    = 60  // elementos de HTML unos dentro de otros
	maxOpenElements = 512 // etiquetas sin cerrar, antes de analizar: el analizador las recorre en cada etiqueta
	// El analizador reabre en cada párrafo las etiquetas de formato sin cerrar, con sus atributos.
	maxOpenFormatting = 32
	maxFormattingCost = 4_000_000 // suma, etiqueta a etiqueta, de lo que pesan las de formato abiertas
)

// authorMark señala, hasta el segundo paso, los elementos que escribió la persona. No sale de renderReadme.
const authorMark = "data-autor"

// userHTML es lo que se apunta del HTML de la persona mientras se pinta un documento.
type userHTML struct {
	containers bool // salió alguna etiqueta que se cierra: hace falta el segundo paso
}

// keyUserHTML lleva el *userHTML al analizador. Sin él, el HTML se reduce a texto.
var keyUserHTML = parser.NewContextKey()

// htmlAllowed son las etiquetas que puede escribir una persona, con sus atributos además de id, title, lang y dir (href, src y
// compañía van aparte, resueltos).
var htmlAllowed = map[string][]string{
	"a": {"name"}, "abbr": nil, "b": nil, "blockquote": nil, "br": nil, "caption": nil, "cite": nil, "code": nil,
	"col": {"span", "width", "height"}, "colgroup": {"span"}, "dd": nil, "del": nil, "details": {"open"},
	"div": {"align", "class"}, "dl": nil, "dt": nil, "em": nil, "figcaption": nil, "figure": nil,
	"h1": {"align"}, "h2": {"align"}, "h3": {"align"}, "h4": {"align"}, "h5": {"align"}, "h6": {"align"},
	"hr": nil, "i": nil, "img": {"width", "height", "align"}, "ins": nil, "kbd": nil, "li": nil, "mark": nil,
	"ol": {"start", "reversed"}, "p": {"align", "class"}, "picture": nil, "pre": nil, "q": nil, "s": nil, "samp": nil,
	"section": {"align", "class"}, "small": nil, "source": nil, "span": nil, "strong": nil, "sub": nil, "summary": nil,
	"sup": nil, "table": {"align", "width", "height"}, "tbody": nil, "td": {"align", "width", "height", "colspan", "rowspan"},
	"tfoot": nil, "th": {"align", "width", "height", "colspan", "rowspan", "scope"}, "thead": nil, "tr": {"align"}, "u": nil,
	"ul": nil, "var": nil, "video": {"width", "height", "muted", "loop", "playsinline"},
}

// htmlDropped se van con todo lo de dentro. Lo que no está ni aquí ni en htmlAllowed se quita dejando su contenido.
var htmlDropped = map[string]bool{
	"script": true, "style": true, "iframe": true, "frameset": true, "object": true, "applet": true, "form": true,
	"button": true, "select": true, "option": true, "textarea": true, "template": true, "noscript": true, "noembed": true,
	"noframes": true, "xmp": true, "plaintext": true, "title": true, "svg": true, "math": true, "marquee": true,
	"portal": true, "dialog": true, "audio": true, "canvas": true,
}

var htmlVoid = map[string]bool{"br": true, "col": true, "hr": true, "img": true, "source": true}

// htmlLayout son las clases de maquetación de un README (web/src/css/readme.css). Ninguna otra clase de una persona sale.
var htmlLayout = map[string]bool{"jh-hero": true, "jh-buttons": true, "jh-columns": true, "jh-cards": true, "jh-gallery": true}

var (
	reDimension  = regexp.MustCompile(`^[0-9]{1,4}%?$`)
	reNumber     = regexp.MustCompile(`^[0-9]{1,3}$`)
	reDescriptor = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,2})?[wx]$`)
	reScheme     = regexp.MustCompile(`^\(\s*prefers-color-scheme\s*:\s*(dark|light)\s*\)$`)
	reWidthQuery = regexp.MustCompile(`^\(\s*(min|max)-width\s*:\s*[0-9]{1,4}px\s*\)$`)
	reMediaType  = regexp.MustCompile(`^(image|video)/[a-z0-9.+-]{1,30}$`)
	reCellStyle  = regexp.MustCompile(`^text-align: ?(left|right|center);?$`) // lo que escribe el motor en una tabla alineada
)

// htmlValue dice cómo queda el valor de un atributo sin direcciones; false lo quita.
func htmlValue(key, v string) (string, bool) {
	switch key {
	case "id", "name":
		v = strings.TrimSpace(v)
		if v == "" || len(v) > maxID || strings.ContainsFunc(v, func(r rune) bool { return r <= ' ' || strings.ContainsRune("\"'<>`", r) }) {
			return "", false
		}
		return idPrefix + strings.TrimPrefix(v, idPrefix), true
	case "title", "lang":
		return v, true
	case "dir":
		return v, v == "ltr" || v == "rtl" || v == "auto"
	case "align":
		v = strings.ToLower(v)
		return v, slices.Contains([]string{"left", "center", "right", "justify", "top", "middle", "bottom"}, v)
	case "class":
		var keep []string
		for _, c := range strings.Fields(v) {
			if htmlLayout[c] && !slices.Contains(keep, c) {
				keep = append(keep, c)
			}
		}
		return strings.Join(keep, " "), len(keep) > 0
	case "width", "height":
		return v, reDimension.MatchString(v)
	case "colspan", "rowspan", "span", "start":
		return v, reNumber.MatchString(v)
	case "scope":
		return v, v == "row" || v == "col" || v == "rowgroup" || v == "colgroup"
	case "open", "reversed", "muted", "loop", "playsinline":
		return "", true
	}
	return "", false
}

// writeUserHTML escribe lo permitido de un trozo de HTML de la persona.
func writeUserHTML(w util.BufWriter, src []byte, res *resolver) {
	hidden, depth := "", 0
	EachHTMLToken(src, func(tt html.TokenType, name string, z *html.Tokenizer) {
		if hidden != "" {
			switch {
			case name != hidden:
			case tt == html.StartTagToken:
				depth++
			case tt == html.EndTagToken:
				if depth--; depth == 0 {
					hidden = ""
				}
			}
			return
		}
		switch tt {
		case html.TextToken:
			_, _ = w.WriteString(html.EscapeString(string(z.Text())))
		case html.StartTagToken, html.SelfClosingTagToken:
			if htmlDropped[name] {
				// Un <svg/> no tiene contenido; un <script/> de HTML sí, la barra no lo cierra.
				if tt == html.StartTagToken || (name != "svg" && name != "math") {
					hidden, depth = name, 1
				}
				return
			}
			if _, ok := htmlAllowed[name]; ok {
				writeUserTag(w, name, z, res)
			}
		case html.EndTagToken:
			if _, ok := htmlAllowed[name]; ok && !htmlVoid[name] {
				res.user.containers = true
				_, _ = w.WriteString("</" + tagName(name) + ">")
			}
		}
	})
}

// tagName baja el <h1> escrito a mano: la página ya tiene el suyo, como con los `#` del markdown.
func tagName(name string) string {
	if name == "h1" {
		return "h2"
	}
	return name
}

// writeUserTag escribe la apertura de una etiqueta permitida, solo con sus atributos permitidos.
func writeUserTag(w util.BufWriter, name string, z *html.Tokenizer, res *resolver) {
	given := map[string]string{} // la primera vez de cada uno, como un navegador
	for more := true; more; {
		var k, v []byte
		k, v, more = z.TagAttr()
		switch key := string(k); key {
		case "id", "title", "lang", "dir", "href", "src", "srcset", "poster", "media", "type", "alt",
			"name", "align", "class", "width", "height", "colspan", "rowspan", "span", "start", "scope",
			"open", "reversed", "muted", "loop", "playsinline":
			if _, seen := given[key]; !seen {
				given[key] = string(v)
			}
		}
	}
	var b strings.Builder
	set := func(k, v string) { b.WriteString(" " + k + `="` + html.EscapeString(v) + `"`) }
	switch name {
	case "a":
		if u := res.link(given["href"]); u != "" {
			if external(strings.ToLower(u)) {
				set("rel", "noopener noreferrer nofollow ugc") // delante: así renderReadme no lo repite
			}
			set("href", u)
		}
	case "img":
		u := res.image(given["src"])
		if u == "" {
			return
		}
		set("src", u)
		set("alt", given["alt"])
		set("loading", "lazy")
		set("decoding", "async")
	case "source":
		media := strings.TrimSpace(given["media"])
		srcset, file := res.srcset(given["srcset"]), res.file(given["src"])
		if srcset == "" && file == "" {
			return
		}
		if x := reScheme.FindStringSubmatch(media); x != nil {
			// Escrito siempre igual y marcado: ForTheme y el shell lo cambian si la persona fuerza un tema.
			set("media", schemeMediaPrefix+x[1]+")")
			set("data-esquema", x[1])
		} else if reWidthQuery.MatchString(media) {
			set("media", media)
		}
		if reMediaType.MatchString(given["type"]) {
			set("type", given["type"])
		}
		if srcset != "" {
			set("srcset", srcset)
		}
		if file != "" {
			set("src", file)
		}
	case "video":
		if u := res.file(given["src"]); u != "" {
			set("src", u)
		}
		if u := res.image(given["poster"]); u != "" {
			set("poster", u)
		}
		set("controls", "")
		set("preload", "metadata")
	case "pre", "table":
		set("tabindex", "0") // se desplazan en horizontal: con tabindex llegan al teclado
	}
	for _, list := range [2][]string{{"id", "title", "lang", "dir"}, htmlAllowed[name]} {
		for _, key := range list {
			if raw, ok := given[key]; ok {
				if v, ok := htmlValue(key, raw); ok {
					set(key, v)
				}
			}
		}
	}
	if !htmlVoid[name] {
		res.user.containers = true
	}
	set(authorMark, "")
	_, _ = w.WriteString("<" + tagName(name) + b.String() + ">")
}

// file es el origen de un vídeo: solo archivos del propio proyecto.
func (s *resolver) file(v string) string {
	u, _, ok := cleanURL(v)
	if !ok || u.Scheme != "" || u.Host != "" {
		return ""
	}
	return s.relative(u, s.o.RawBase)
}

// srcset reescribe cada candidato como una imagen; si ninguno queda, "".
func (s *resolver) srcset(v string) string {
	var out []string
	for c := range strings.SplitSeq(v, ",") {
		f := strings.Fields(c)
		if len(f) == 0 || len(f) > 2 || (len(f) == 2 && !reDescriptor.MatchString(f[1])) {
			continue
		}
		u := s.image(f[0])
		if u == "" {
			continue
		}
		if len(f) == 2 {
			u += " " + f[1]
		}
		out = append(out, u)
	}
	return strings.Join(out, ", ")
}

// ---------- el segundo paso ----------

var formattingTags = map[string]bool{"a": true, "b": true, "big": true, "code": true, "em": true, "font": true, "i": true,
	"nobr": true, "s": true, "small": true, "strike": true, "strong": true, "tt": true, "u": true}

var voidTags = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true}

// parsable dice si el documento se puede entregar al analizador de árbol, en una pasada del tokenizador. Es prudente: una
// etiqueta solo se da por cerrada si su cierre llega cuando es la última abierta.
func parsable(doc string) bool {
	type open struct {
		name   string
		weight int // 0 si no es de formato
	}
	var stack []open
	formatting, weight, cost := 0, 0, 0
	pop := func() {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if top.weight > 0 {
			formatting--
			weight -= top.weight
		}
	}
	z := html.NewTokenizer(strings.NewReader(doc))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return true
		case html.StartTagToken:
			b, more := z.TagName()
			name := string(b)
			size := 1
			for more {
				var k, v []byte
				k, v, more = z.TagAttr()
				size += 1 + (len(k)+len(v))/32
			}
			// Un <a> nuevo cierra el anterior.
			if name == "a" && len(stack) > 0 && stack[len(stack)-1].name == "a" {
				pop()
			}
			if !voidTags[name] {
				o := open{name: name}
				if formattingTags[name] {
					o.weight = size
					formatting++
					weight += size
				}
				stack = append(stack, o)
			}
			if cost += weight; len(stack) > maxOpenElements || formatting > maxOpenFormatting || cost > maxFormattingCost {
				return false
			}
		case html.EndTagToken:
			b, _ := z.TagName()
			if len(stack) > 0 && stack[len(stack)-1].name == string(b) {
				pop()
			}
			if cost += weight; cost > maxFormattingCost {
				return false
			}
		}
	}
}

// balance lee el documento como un navegador dentro de un <div> y lo vuelve a escribir: todo queda cerrado y dentro de él.
// Pasar de un tope es un pánico overLimit, como en el resto del pintado.
func balance(doc string, source int) string {
	if !parsable(doc) {
		panic(overLimit{})
	}
	root := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	nodes, err := html.ParseFragment(strings.NewReader(doc), root)
	if err != nil {
		panic(overLimit{})
	}
	for _, n := range nodes {
		root.AppendChild(n)
	}
	settle(root, 0, false, false)
	w := &cappedWriter{max: min(max(newCapped(source).max, 2*len(doc)), maxOutput)}
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		if err := html.Render(w, c); err != nil {
			panic(overLimit{})
		}
	}
	return w.b.String()
}

// prePhrasing es lo único que queda dentro de un <pre>, para que lo que se ve sea lo que se lleva quien lo selecciona. Un
// desplegable cerrado o un <video> esconderían texto; <sub>, <sup> y <small> anidados lo encogen o lo sacan del bloque; <del>
// y <s> lo tachan; el alt de una imagen y las comillas de <q> se ven y no se copian.
var prePhrasing = map[string]bool{"a": true, "abbr": true, "b": true, "br": true, "cite": true, "code": true, "em": true,
	"i": true, "ins": true, "kbd": true, "mark": true, "samp": true, "span": true, "strong": true, "u": true, "var": true}

// formulaText es la fórmula como la escribió la persona. Su <math> guarda además el TeX en un <annotation> que no se ve y que
// el botón «Copiar» se llevaría; en un <pre> sale solo esto.
func formulaText(n *html.Node) string {
	delim, tex := "$", ""
	for _, a := range n.Attr {
		switch {
		case a.Key == "alttext":
			tex = a.Val
		case a.Key == "display" && a.Val == "block":
			delim = "$$"
		}
	}
	if n.Data != "math" || tex == "" {
		return ""
	}
	return delim + tex + delim
}

// settle cierra el segundo paso. wrapped es que n está dentro de HTML de la persona: ahí un bloque de código no lleva botón
// «Copiar», porque lo que envuelve puede cambiar cómo se ve. Devuelve si dentro de n había algún elemento suyo.
func settle(n *html.Node, depth int, inPre, wrapped bool) (authored bool) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		switch c.Type {
		case html.TextNode:
		case html.ElementNode:
			refuse(c)
			mine := takeAuthorMark(c)
			authored = authored || mine
			d := depth
			if c.Namespace == "" { // las fórmulas tienen su propio tope (mathml.go)
				d++
			}
			if d > maxHTMLDepth {
				panic(overLimit{})
			}
			if inPre && c.Namespace != "" {
				// Fórmulas e iconos: fuera enteros; de una fórmula queda su texto.
				if tex := formulaText(c); tex != "" {
					n.InsertBefore(&html.Node{Type: html.TextNode, Data: tex}, c)
				}
				n.RemoveChild(c)
				break
			}
			if inPre || c.Data == "pre" { // la dirección del texto de un bloque no se cambia
				c.Attr = slices.DeleteFunc(c.Attr, func(a html.Attribute) bool { return a.Key == "dir" })
			}
			if inPre && !prePhrasing[c.Data] {
				// Fuera la etiqueta, dentro su contenido, que se mira a continuación.
				if c.FirstChild != nil {
					next = c.FirstChild
				}
				for k := c.FirstChild; k != nil; k = c.FirstChild {
					c.RemoveChild(k)
					n.InsertBefore(k, c)
				}
				n.RemoveChild(c)
				break
			}
			inside := settle(c, d, inPre || c.Data == "pre", wrapped || mine && !plainDetails(c))
			authored = authored || inside
			if c.Data == "pre" {
				codeLast(c)
				// Ni envuelto ni con algo de la persona dentro (una etiqueta sin cerrar que el analizador reabre ahí).
				if wrapped || mine || inside {
					c.Attr = slices.DeleteFunc(c.Attr, func(a html.Attribute) bool { return a.Key == "class" })
				}
			}
		default:
			n.RemoveChild(c)
		}
		c = next
	}
	return authored
}

func takeAuthorMark(n *html.Node) bool {
	all := len(n.Attr)
	n.Attr = slices.DeleteFunc(n.Attr, func(a html.Attribute) bool { return a.Key == authorMark })
	return len(n.Attr) < all
}

// plainDetails es el único elemento de la persona que deja el botón a lo que envuelve: un <details> sin nada que cambie cómo
// se ve.
func plainDetails(n *html.Node) bool {
	return n.Data == "details" && !slices.ContainsFunc(n.Attr, func(a html.Attribute) bool {
		return a.Key == "class" || a.Key == "align" || a.Key == "dir" || a.Key == "style"
	})
}

// codeLast mete en el <code> con el que empieza un <pre> lo que venga detrás: copiar.go toma de `<pre><code>` a
// `</code></pre>`, y así es un solo bloque y se copia lo que se ve.
func codeLast(pre *html.Node) {
	code := pre.FirstChild
	if code == nil || code.Type != html.ElementNode || code.Data != "code" {
		return
	}
	for s := code.NextSibling; s != nil; s = code.NextSibling {
		pre.RemoveChild(s)
		code.AppendChild(s)
	}
}

var refused = map[string]bool{"script": true, "style": true, "iframe": true, "frame": true, "object": true, "embed": true,
	"form": true, "meta": true, "base": true, "link": true, "template": true, "noscript": true, "noembed": true,
	"noframes": true, "textarea": true, "select": true, "button": true, "title": true, "xmp": true, "plaintext": true,
	"applet": true, "audio": true, "canvas": true}

// refuse es la segunda barrera: ni el filtro ni el motor escriben esto. Si apareciera, el README sale sin su HTML.
func refuse(n *html.Node) {
	if refused[n.Data] {
		panic(overLimit{})
	}
	for _, a := range n.Attr {
		k := strings.ToLower(a.Key)
		bad := strings.HasPrefix(k, "on") || strings.HasPrefix(k, "hx-") || strings.HasPrefix(k, "sse-") || strings.HasPrefix(k, "ws-") ||
			(strings.HasPrefix(k, "data-") && k != "data-esquema" && k != authorMark) ||
			k == "srcdoc" || k == "action" || k == "formaction" || k == "ping" || k == "target" ||
			(k == "style" && !((n.Data == "td" || n.Data == "th") && reCellStyle.MatchString(a.Val)))
		if bad {
			panic(overLimit{})
		}
	}
}

// ---------- la operación del pintor ----------

// readmeHTMLPage es md.readme.html en el proceso pintor: el README con su HTML. Si pasa un tope o hace fallar al analizador,
// devuelve pintor.ErrNotPainted: el grupo lo recuerda por su contenido y lo pide sin HTML. Solo la llaman el pintor y las
// pruebas.
func readmeHTMLPage(src []byte, o HTMLOptions) (page readmePage, err error) {
	if tooCostly(src) {
		return readmePage{}, pintor.ErrNotPainted
	}
	defer func() {
		if recover() != nil { // un tope (overLimit) o un fallo que este mismo texto repetiría
			page, err = readmePage{}, pintor.ErrNotPainted
		}
	}()
	return pageOf(renderReadme(src, o, &userHTML{}))
}
