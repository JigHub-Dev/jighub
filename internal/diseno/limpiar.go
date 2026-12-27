// Package diseno prepara el diseño de perfil que escribe una persona (HTML y CSS) para enseñarlo dentro de un marco aislado.
//
// La barrera de seguridad no es este filtro sino el marco: un documento sin scripts (sandbox) con una CSP que no deja pedir
// nada fuera de jighub (internal/web/diseno.go). Aquí se quita lo que no funcionaría o serviría para engañar, se reescriben
// enlaces e imágenes, y se dice qué se quitó. Es texto ajeno: corre en `jighub pintar` (internal/pintor).
package diseno

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
	"golang.org/x/net/idna"

	"jighub/internal/idioma"
	"jighub/internal/pintor"
	"jighub/internal/textos"
)

const (
	MaxSource = 256 << 10 // HTML y CSS juntos
	maxOutput = 1 << 20
	maxNodes  = 6000
	maxDepth  = 64
	maxImages = 20
	maxNotes  = 20
)

var ErrTooBig = idioma.NuevoError(textos.ComunidadDominioDisenoGrande)

// Blocks son los bloques de jighub que se colocan con <jh-NOMBRE>. Cada uno sale una sola vez.
var Blocks = []string{"readme", "fijados", "calendario", "actividad", "agentes", "organizaciones", "datos", "foto", "seguidores", "insignias"}

// OrgBlocks son los de la página de una organización: los que tienen algo que enseñar de ella.
var OrgBlocks = []string{"readme", "fijados", "proyectos", "miembros", "datos", "seguidores"}

// Rules es lo que hace falta saber para juzgar un enlace.
type Rules struct {
	Host     string   // el de esta instalación
	Reserved []string // primeras partes de una ruta que no son de una persona ni de un proyecto (/oauth, /api…)
	Blocks   []string // los bloques que admite el diseño; nil: los de un perfil
}

func (r Rules) blocks() []string {
	if r.Blocks != nil {
		return r.Blocks
	}
	return Blocks
}

// Page es el diseño ya limpio. Body lleva una marca Marker(nombre) donde va cada bloque, y «jh-img:N~» donde va la imagen
// Images[N] (quien lo sirve pone la dirección firmada del proxy).
type Page struct {
	Body, CSS string
	Blocks    []string
	Images    []string
	Removed   []string
}

// enEspanol es el contexto con el que se escribe en español lo que no depende de quien mira.
var enEspanol = idioma.Con(context.Background(), string(idioma.ES))

// fixedNotes son los avisos sin datos; dataNotes, los que nombran algo. Lo que lleva dato va antes cuanto más largo es su
// molde, para que «Atributo x: no se admite» no se lea como «x: no se admite».
var (
	fixedNotes = []idioma.Texto{textos.ComunidadDominioDisenoImagen, textos.ComunidadDominioDisenoImagenesMas, textos.ComunidadDominioDisenoURLEscape, textos.ComunidadDominioDisenoImageSet, textos.ComunidadDominioDisenoImport, textos.ComunidadDominioDisenoFuentes, textos.ComunidadDominioDisenoStyle, textos.ComunidadDominioDisenoEnlace}
	dataNotes  = []idioma.Con1[string]{textos.ComunidadDominioDisenoNoBloque, textos.ComunidadDominioDisenoBloqueRepetido, textos.ComunidadDominioDisenoAtributo, textos.ComunidadDominioDisenoConservaDentro, textos.ComunidadDominioDisenoNoAdmite}
)

// RemovedIn es Removed en el idioma de ctx. Removed va en español porque la página se limpia en otro proceso.
func (p Page) RemovedIn(ctx context.Context) []string {
	if idioma.Actual(ctx) == idioma.ES || p.Removed == nil {
		return p.Removed
	}
	out := make([]string, len(p.Removed))
	for i, s := range p.Removed {
		out[i] = noteIn(ctx, s)
	}
	return out
}

func noteIn(ctx context.Context, s string) string {
	for _, t := range fixedNotes {
		if t.En(idioma.ES) == s {
			return t.T(ctx)
		}
	}
	for _, t := range dataNotes {
		before, after, _ := strings.Cut(t.T(enEspanol, "\x00"), "\x00")
		if data, ok := strings.CutPrefix(s, before); ok {
			if data, ok = strings.CutSuffix(data, after); ok {
				return t.T(ctx, data)
			}
		}
	}
	return s
}

// Marker es el hueco de un bloque. Los comentarios de la persona se quitan, así que no puede escribirlo.
func Marker(block string) string { return "<!--jh:" + block + "-->" }

// joined junta el HTML y el CSS en el texto que va al pintor, con el largo del HTML delante. El pintor recuerda lo que no
// pudo pintar por la operación y el texto, sin las opciones: si el CSS fuera en ellas, un CSS hostil condenaría el mismo
// HTML de otra persona (el de los bloques es igual para casi todos).
func joined(htmlSrc, css string) []byte {
	b := strconv.AppendInt(nil, int64(len(htmlSrc)), 10)
	return append(append(append(b, '\n'), htmlSrc...), css...)
}

func split(src []byte) (htmlSrc []byte, css string, err error) {
	head, rest, _ := bytes.Cut(src, []byte{'\n'})
	n, err := strconv.Atoi(string(head))
	if err != nil || n < 0 || n > len(rest) {
		return nil, "", errors.New("diseño mal formado") // idioma: no
	}
	return rest[:n], string(rest[n:]), nil
}

func init() {
	pintor.Register("diseno.limpiar", func(src []byte, r Rules) (Page, error) {
		htmlSrc, css, err := split(src)
		if err != nil {
			return Page{}, err
		}
		return clean(htmlSrc, css, r)
	})
}

// Clean limpia el HTML y el CSS de un diseño.
func Clean(ctx context.Context, htmlSrc, css string, r Rules) (Page, error) {
	if len(htmlSrc)+len(css) > MaxSource {
		return Page{}, ErrTooBig
	}
	return pintor.Do(ctx, "diseno.limpiar", joined(htmlSrc, css), r, func() (Page, error) { return clean([]byte(htmlSrc), css, r) })
}

// allowed son los elementos que se quedan.
var allowed = set("a abbr address article aside b bdi bdo blockquote br caption center cite code col colgroup dd del details dfn div dl dt " + // idioma: no
	"em figcaption figure footer h1 h2 h3 h4 h5 h6 header hr i img ins kbd li main mark nav ol p pre q rp rt ruby s samp section small " +
	"span strong sub summary sup table tbody td tfoot th thead time tr u ul var wbr")

// dropped se van con todo lo que llevan dentro; lo demás desconocido se va dejando su contenido.
var dropped = set("applet area audio base canvas embed frame frameset head iframe input link map math meta noembed noframes noscript " +
	"object plaintext portal script select slot source style svg template textarea title track video xmp")

func set(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

type cleaner struct {
	rules Rules
	page  Page
	nodes int
}

func (c *cleaner) note(s string) {
	if len(c.page.Removed) < maxNotes && !slices.Contains(c.page.Removed, s) {
		c.page.Removed = append(c.page.Removed, s)
	}
}

func (c *cleaner) image(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		c.note(textos.ComunidadDominioDisenoImagen.En(idioma.ES))
		return "", false
	}
	i := slices.Index(c.page.Images, raw)
	if i < 0 {
		if len(c.page.Images) >= maxImages {
			c.note(textos.ComunidadDominioDisenoImagenesMas.En(idioma.ES))
			return "", false
		}
		i, c.page.Images = len(c.page.Images), append(c.page.Images, raw)
	}
	return "jh-img:" + strconv.Itoa(i) + "~", true // el cierre no cambia al escapar el HTML
}

var cssURL = regexp.MustCompile(`(?i)url\(\s*(?:"(https?://[^"\\]*)"|'(https?://[^'\\]*)'|(https?://[^'")\s\\]+))\s*\)`)

// Una url() escrita con escapes y un image-set() con la dirección entre comillas no pasan por el proxy, y la política de la
// página no deja cargarlas: se avisa, como con lo demás.
var (
	cssAnyURL   = regexp.MustCompile(`(?i)(?:u|\\0{0,4}[57]5 ?)(?:r|\\r|\\0{0,4}[57]2 ?)(?:l|\\l|\\0{0,4}[46]c ?)\(\s*(?:"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|(?:[^)\\]|\\.)*)`)
	cssImageSet = regexp.MustCompile(`(?i)image-set\(((?:[^()]|\([^()]*\))*)\)`)
	cssWrapped  = regexp.MustCompile(`(?i)(?:url|type)\(\s*(?:"[^"]*"|'[^']*'|[^)]*)\s*\)`)
)

func (c *cleaner) unloadable(css string) {
	for _, m := range cssAnyURL.FindAllString(css, -1) {
		if strings.Contains(m, `\`) {
			c.note(textos.ComunidadDominioDisenoURLEscape.En(idioma.ES))
			break
		}
	}
	for _, m := range cssImageSet.FindAllStringSubmatch(css, -1) {
		if strings.ContainsAny(cssWrapped.ReplaceAllString(m[1], ""), `"'`) {
			c.note(textos.ComunidadDominioDisenoImageSet.En(idioma.ES))
			break
		}
	}
}

func (c *cleaner) urls(css string) string {
	return cssURL.ReplaceAllStringFunc(css, func(m string) string {
		g := cssURL.FindStringSubmatch(m)
		if src, ok := c.image(g[1] + g[2] + g[3]); ok {
			return `url("` + src + `")`
		}
		return "none"
	})
}

func (c *cleaner) css(css string) string {
	low := strings.ToLower(css)
	if strings.Contains(low, "@import") {
		c.note(textos.ComunidadDominioDisenoImport.En(idioma.ES))
	}
	if strings.Contains(low, "@font-face") {
		c.note(textos.ComunidadDominioDisenoFuentes.En(idioma.ES))
	}
	c.unloadable(css)
	// Que nada cierre el <style> donde va.
	return strings.ReplaceAll(c.urls(css), "</", `<\/`)
}

func clean(src []byte, css string, r Rules) (Page, error) {
	c := &cleaner{rules: r}
	root := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(string(src)), root)
	if err != nil {
		return Page{}, ErrTooBig
	}
	out := &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div}
	for _, n := range nodes {
		if err := c.walk(out, n, 0); err != nil {
			return Page{}, err
		}
	}
	var b strings.Builder
	for n := out.FirstChild; n != nil; n = n.NextSibling {
		if err := html.Render(&b, n); err != nil || b.Len() > maxOutput {
			return Page{}, ErrTooBig
		}
	}
	c.page.Body, c.page.CSS = b.String(), c.css(css)
	if len(c.page.CSS) > maxOutput {
		return Page{}, ErrTooBig
	}
	return c.page, nil
}

func (c *cleaner) walk(dst, n *html.Node, depth int) error {
	if c.nodes++; c.nodes > maxNodes || depth > maxDepth {
		return ErrTooBig
	}
	switch n.Type {
	case html.TextNode:
		dst.AppendChild(&html.Node{Type: html.TextNode, Data: n.Data})
		return nil
	case html.ElementNode:
	default:
		return nil // comentarios y doctype
	}
	if name, ok := strings.CutPrefix(n.Data, "jh-"); ok {
		switch {
		case !slices.Contains(c.rules.blocks(), name):
			c.note(textos.ComunidadDominioDisenoNoBloque.T(enEspanol, "<jh-"+name+">"))
		case slices.Contains(c.page.Blocks, name):
			c.note(textos.ComunidadDominioDisenoBloqueRepetido.T(enEspanol, "<jh-"+name+">"))
		default:
			c.page.Blocks = append(c.page.Blocks, name)
			dst.AppendChild(&html.Node{Type: html.CommentNode, Data: "jh:" + name})
		}
		// Sin cerrar, el navegador mete dentro lo que sigue: se conserva detrás del bloque.
		return c.children(dst, n, depth)
	}
	if n.Namespace != "" || dropped[n.Data] {
		c.note(textos.ComunidadDominioDisenoNoAdmite.T(enEspanol, "<"+n.Data+">"))
		return nil
	}
	if !allowed[n.Data] {
		c.note(textos.ComunidadDominioDisenoConservaDentro.T(enEspanol, "<"+n.Data+">"))
		return c.children(dst, n, depth)
	}
	el := &html.Node{Type: html.ElementNode, Data: n.Data, DataAtom: n.DataAtom}
	for _, a := range n.Attr {
		c.attr(el, n.Data, a)
	}
	dst.AppendChild(el)
	return c.children(el, n, depth)
}

func (c *cleaner) children(dst, n *html.Node, depth int) error {
	for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
		if err := c.walk(dst, ch, depth+1); err != nil {
			return err
		}
	}
	return nil
}

var plainAttrs = set("class id title lang dir role open datetime colspan rowspan headers scope start reversed value alt width height loading")

func (c *cleaner) attr(el *html.Node, tag string, a html.Attribute) {
	keep := func(k, v string) { el.Attr = append(el.Attr, html.Attribute{Key: k, Val: v}) }
	switch {
	case a.Namespace != "":
	case plainAttrs[a.Key] || strings.HasPrefix(a.Key, "aria-") || strings.HasPrefix(a.Key, "data-"):
		keep(a.Key, a.Val)
	case a.Key == "style":
		// Un !important en el atributo ganaría a las reglas de jighub (menos movimiento); con «\» se puede escribir a escondidas.
		if strings.ContainsAny(a.Val, `!\`) {
			c.note(textos.ComunidadDominioDisenoStyle.En(idioma.ES))
			return
		}
		keep("style", c.urls(a.Val))
	case a.Key == "src" && tag == "img":
		if v, ok := c.image(a.Val); ok {
			keep("src", v)
		}
	case a.Key == "href" && tag == "a":
		href, away, ok := c.rules.Link(a.Val)
		if !ok {
			c.note(textos.ComunidadDominioDisenoEnlace.En(idioma.ES))
			return
		}
		keep("href", href)
		if away {
			keep("target", "_top")
			keep("rel", "noopener noreferrer nofollow ugc")
		}
	default:
		c.note(textos.ComunidadDominioDisenoAtributo.T(enEspanol, a.Key))
	}
}

// Link decide adónde puede llevar un enlace escrito por una persona. away es falso para un ancla de la misma página. La
// dirección se mira como la resolvería un navegador: lo que acabe en otro sitio pasa por /enlace, que enseña la dirección
// real; en jighub, solo a perfiles y proyectos (nunca a /oauth, /sso o /api) y con la ruta ya resuelta.
func (r Rules) Link(raw string) (href string, away, ok bool) {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "#") {
		return raw, false, true
	}
	// El navegador toma «\» por «/» y borra tabuladores y saltos: con ellos no se va a donde se lee.
	if len(raw) > 2000 || strings.ContainsRune(raw, '\\') || strings.ContainsFunc(raw, unicode.IsControl) {
		return "", false, false
	}
	// Para un navegador «//x» y «///x» son el sitio x (salta todas las barras); para url.Parse, no.
	if strings.HasPrefix(raw, "//") {
		raw = "https://" + strings.TrimLeft(raw, "/")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.Opaque != "" {
		return "", false, false
	}
	switch u.Scheme {
	case "http", "https":
		if u.Host == "" {
			return "", false, false
		}
		written := u.Host
		ours, valid := Site(u, r.Host)
		if !valid {
			return "", false, false
		}
		if !ours {
			return "/enlace?u=" + url.QueryEscape(u.String()), true, true
		}
		if !strings.EqualFold(written, r.Host) { // jighub escrito de otra manera: otro puerto, punto final
			return "", false, false
		}
	case "":
	default:
		return "", false, false
	}
	// Sin «//», «.» ni «..»: la ruta que se comprueba es la misma a la que se llega. Aquí solo sale una ruta que empieza por
	// una sola «/».
	p := u.Path
	clean := path.Clean(p)
	if !strings.HasPrefix(p, "/") || (p != clean && p != clean+"/") || strings.ContainsRune(p, '\\') ||
		strings.ContainsFunc(p, unicode.IsControl) || strings.Contains(strings.ToLower(u.EscapedPath()), "%2f") {
		return "", false, false
	}
	seg := strings.Split(strings.Trim(p, "/"), "/")
	switch {
	case seg[0] == "":
		return "", false, false
	case len(seg) >= 3 && strings.EqualFold(seg[2], "crudo"): // un SVG propio abierto ahí parecería una pantalla de jighub
		return "", false, false
	case seg[0] == "u" && len(seg) >= 3 && strings.HasPrefix(seg[2], "diseno-"): // las rutas del marco sirven archivos, no páginas
		return "", false, false
	case seg[0] == "u" && len(seg) >= 2:
	case slices.Contains(r.Reserved, strings.ToLower(seg[0])):
		return "", false, false
	}
	dest := &url.URL{Path: p, Fragment: u.Fragment}
	// De la consulta solo sobrevive la pestaña de un perfil.
	switch tab := u.Query().Get("pestana"); tab {
	case "proyectos", "destacados", "seguidores", "siguiendo":
		if seg[0] == "u" {
			dest.RawQuery = "pestana=" + tab
		}
	}
	out := dest.String()
	return out, true, true
}

var hostProfile = idna.New(idna.MapForLookup(), idna.StrictDomainName(false))

func hostName(h string) (string, bool) {
	if strings.Contains(h, ":") { // IPv6
		return strings.ToLower(h), true
	}
	a, err := hostProfile.ToASCII(h)
	a = strings.TrimRight(a, ".")
	return a, err == nil && a != ""
}

// Site deja el host de u como lo resolvería un navegador (minúsculas y punycode: un nombre con letras de otro alfabeto se ve
// como lo que es) y dice si es el de own («host» o «host:puerto»), en cualquier puerto. valid es falso si no es un nombre.
func Site(u *url.URL, own string) (ours, valid bool) {
	name, valid := hostName(u.Hostname())
	if !valid {
		return false, false
	}
	mine, _ := hostName((&url.URL{Host: own}).Hostname())
	host := name
	if strings.Contains(name, ":") {
		host = "[" + name + "]"
	}
	if p := u.Port(); p != "" {
		host += ":" + p
	}
	u.Host = host
	return name == mine, true
}

// Relink pasa por las mismas reglas los enlaces e imágenes de un bloque que pintó jighub (el README lleva los de la persona).
// moves cambia el principio de la dirección de una imagen: {por dónde va en el resto de jighub, por dónde la pide el marco}.
func Relink(block string, r Rules, moves ...[2]string) string {
	z := html.NewTokenizer(strings.NewReader(block))
	var b strings.Builder
	for {
		switch tt := z.Next(); tt {
		case html.ErrorToken:
			return b.String()
		case html.StartTagToken, html.SelfClosingTagToken:
			raw := string(z.Raw())
			t := z.Token()
			if t.Data != "a" && t.Data != "img" {
				b.WriteString(raw)
				continue
			}
			attrs := t.Attr[:0:0]
			for _, a := range t.Attr {
				switch {
				case t.Data == "a" && a.Key == "href":
					href, away, ok := r.Link(a.Val)
					if !ok {
						continue
					}
					a.Val = href
					attrs = append(attrs, a)
					if away {
						attrs = append(attrs, html.Attribute{Key: "target", Val: "_top"})
					}
					continue
				case t.Data == "a" && a.Key == "target":
					continue
				case t.Data == "img" && a.Key == "src":
					for _, m := range moves {
						if rest, ok := strings.CutPrefix(a.Val, m[0]); ok {
							a.Val = m[1] + rest
							break
						}
					}
				}
				attrs = append(attrs, a)
			}
			t.Attr = attrs
			b.WriteString(t.String())
		default:
			b.Write(z.Raw())
		}
	}
}
