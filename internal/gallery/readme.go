package gallery

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"image"
	_ "image/jpeg" // DecodeConfig de JPEG
	_ "image/png"  // DecodeConfig de PNG
	"io"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
	ghtml "github.com/yuin/goldmark/renderer/html"
	"golang.org/x/net/html"

	"jighub/internal/imaging"
	"jighub/internal/md"
	"jighub/internal/pintor"
)

const (
	// maxSummary es el tope de la frase de la tarjeta, en caracteres, con los puntos suspensivos.
	maxSummary = 160
	// MaxImageBytes es lo más grande que puede pesar una imagen del repositorio para servir de portada.
	MaxImageBytes = 5 << 20
	// minImageW y minImageH son el tamaño mínimo de una imagen para no tomarla por un icono o un logo diminuto.
	minImageW, minImageH = 300, 150
	// maxImageTries es cuántas imágenes del repositorio se abren como mucho para medirlas.
	maxImageTries = 8
)

var readmeEngine = goldmark.New(
	goldmark.WithExtensions(extension.GFM, extension.Footnote, md.Limits),
	goldmark.WithRendererOptions(ghtml.WithUnsafe()), // solo se leen texto y direcciones: este HTML no se enseña a nadie
)

// FromReadme saca de un README la frase (primera oración, texto plano, hasta 160 caracteres) y la primera imagen útil: una
// URL https de fuera o una ruta dentro del repositorio. `dir` es la carpeta del README («» en la raíz) y `open` lee un
// archivo del repositorio (para medir las imágenes); si falla, esa imagen se salta. Sin frase o sin imagen devuelve «»:
// nunca se inventa. Un error es que no se pudo leer, no que no tenga nada. ctx dice de quién es (ver tope.Who), para el
// reparto del pintor.
func FromReadme(ctx context.Context, dir string, src []byte, open func(name string) ([]byte, error)) (summary, img string, err error) {
	// Analizar el README lo hace el proceso pintor; las imágenes se abren y se miden aquí.
	read, err := pintor.Do(ctx, "gallery.readme", src, "", func() (readmeText, error) { return readReadme(src), nil })
	switch {
	case errors.Is(err, pintor.ErrNotPainted):
		return "", "", nil // es el propio README: sin tarjeta
	case err != nil:
		return "", "", err // no se sabe qué dice: la tarjeta guardada se queda
	}
	return read.Summary, pickImage(read.Images, dir, open), nil
}

// readmeText es lo que sale de analizar un README.
type readmeText struct {
	Summary string
	Images  []imgRef
	Lead    []imgRef // las de antes del primer texto (hero.go)
}

func readReadme(src []byte) readmeText {
	src = bytes.TrimPrefix(src, []byte("\ufeff"))
	if !utf8.Valid(src) {
		return readmeText{}
	}
	out, ok := md.ConvertForReading(readmeEngine, stripFrontMatter(src))
	if !ok {
		return readmeText{}
	}
	nodes := outline([]byte(out))
	var refs []imgRef
	for _, n := range nodes {
		images(n, &refs)
	}
	return readmeText{pickSummary(nodes), refs, leading(nodes)}
}

func init() {
	pintor.Register("gallery.readme", func(src []byte, _ string) (readmeText, error) { return readReadme(src), nil })
}

const (
	maxOutlineDepth = 60
	maxOutlineNodes = 20_000 // la frase y la portada están al principio
)

var voidElements = map[string]bool{"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "param": true, "source": true, "track": true, "wbr": true}

// outline arma, con el tokenizador y una pila, lo justo del HTML para leer su texto y sus imágenes. No es el algoritmo de un
// navegador a propósito: ese reabre etiquetas y puede pedir gigabytes con un README hostil. Aquí el trabajo es lineal.
func outline(src []byte) []*html.Node {
	root := &html.Node{Type: html.ElementNode, Data: "body"}
	stack := []*html.Node{root}
	count := 0
	md.EachHTMLToken(src, func(tt html.TokenType, name string, z *html.Tokenizer) {
		if count >= maxOutlineNodes {
			return
		}
		top := stack[len(stack)-1]
		switch tt {
		case html.TextToken:
			top.AppendChild(&html.Node{Type: html.TextNode, Data: string(z.Text())})
			count++
		case html.StartTagToken, html.SelfClosingTagToken:
			el := &html.Node{Type: html.ElementNode, Data: name}
			for more := true; more; {
				var k, v []byte
				k, v, more = z.TagAttr()
				switch key := string(k); key {
				case "src", "alt", "width", "height":
					el.Attr = append(el.Attr, html.Attribute{Key: key, Val: string(v)})
				}
			}
			top.AppendChild(el)
			count++
			if tt == html.StartTagToken && !voidElements[name] && len(stack) <= maxOutlineDepth {
				stack = append(stack, el)
			}
		case html.EndTagToken:
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].Data == name {
					stack = stack[:i]
					break
				}
			}
		}
	})
	var nodes []*html.Node
	for c := root.FirstChild; c != nil; c = c.NextSibling {
		nodes = append(nodes, c)
	}
	return nodes
}

func stripFrontMatter(src []byte) []byte {
	if !bytes.HasPrefix(src, []byte("---\n")) && !bytes.HasPrefix(src, []byte("---\r\n")) {
		return src
	}
	rest := src[bytes.IndexByte(src, '\n')+1:]
	for off := 0; off < len(rest); {
		end := bytes.IndexByte(rest[off:], '\n')
		if end < 0 {
			end = len(rest) - off
		}
		if line := strings.TrimRight(string(rest[off:off+end]), "\r "); line == "---" || line == "..." {
			return rest[min(off+end+1, len(rest)):]
		}
		off += end + 1
	}
	return src
}

// ---------- la frase ----------

// noProse son los elementos cuyo texto no describe el proyecto: títulos, código, tablas, listas, menús y añadidos.
var noProse = map[string]bool{
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "pre": true, "table": true, "ul": true, "ol": true,
	"dl": true, "nav": true, "details": true, "summary": true, "sup": true, "script": true, "style": true, "picture": true,
	"img": true, "svg": true, "video": true, "button": true, "figcaption": true, "kbd": true,
}

var blockEls = map[string]bool{
	"p": true, "div": true, "blockquote": true, "center": true, "section": true, "article": true, "header": true, "footer": true,
	"figure": true, "li": true, "hr": true, "br": true, "main": true, "aside": true,
}

// prose junta el texto de un párrafo y cuánto de él es texto de enlaces.
type prose struct {
	text        strings.Builder
	chars, link int
	found       string
}

func (p *prose) add(s string, inLink bool) {
	p.text.WriteString(s)
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			p.chars++
			if inLink {
				p.link++
			}
		}
	}
}

// flush cierra el párrafo en curso y, si describe algo, se queda con su primera oración.
func (p *prose) flush() {
	text, chars, link := p.text.String(), p.chars, p.link
	p.text.Reset()
	p.chars, p.link = 0, 0
	if p.found != "" || chars == 0 || link*10 >= chars*7 { // una fila de enlaces es un menú
		return
	}
	s := firstSentence(cleanText(text))
	if utf8.RuneCountInString(s) < 10 || len(strings.Fields(s)) < 2 || strings.HasSuffix(s, ":") || strings.IndexFunc(s, unicode.IsLetter) < 0 {
		return
	}
	p.found = truncate(s, maxSummary)
}

func (p *prose) walk(n *html.Node, inLink bool) {
	if p.found != "" {
		return
	}
	switch n.Type {
	case html.TextNode:
		p.add(n.Data, inLink)
		return
	case html.ElementNode:
	default:
		return
	}
	name := n.Data
	if noProse[name] {
		if !inlineSkip[name] {
			p.flush()
		}
		return
	}
	if name == "blockquote" && strings.HasPrefix(strings.TrimSpace(textOf(n)), "[!") { // alerta de GitHub: un aviso, no la descripción
		p.flush()
		return
	}
	block := blockEls[name]
	if block {
		p.flush()
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		p.walk(c, inLink || name == "a")
	}
	if block {
		p.flush()
	}
}

// inlineSkip no corta el párrafo en el que aparecen.
var inlineSkip = map[string]bool{"img": true, "sup": true, "svg": true, "picture": true, "kbd": true, "button": true}

func textOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(textOf(c))
	}
	return b.String()
}

func pickSummary(nodes []*html.Node) string {
	var p prose
	for _, n := range nodes {
		p.walk(n, false)
	}
	p.flush()
	return p.found
}

var shortcode = regexp.MustCompile(`:[a-z0-9_+-]*[a-z][a-z0-9_+-]*:`)

// cleanText quita códigos de emoji, caracteres de control (también los que invierten el sentido del texto) y espacios de más.
func cleanText(s string) string {
	s = shortcode.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case r == '\u200d': // une los emoji compuestos
			return r
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

var abbreviations = map[string]bool{"e.g": true, "i.e": true, "p.ej": true, "ej": true, "vs": true, "sr": true, "sra": true,
	"dr": true, "dra": true, "aprox": true, "cf": true, "núm": true, "num": true, "st": true, "mr": true, "mrs": true} // idioma: no (abreviaturas que no cierran frase)

// firstSentence corta en el primer punto que de verdad cierra una oración.
func firstSentence(s string) string {
	r := []rune(s)
	for i, c := range r {
		if c == '。' {
			return string(r[:i+1])
		}
		if c != '.' && c != '!' && c != '?' {
			continue
		}
		j := i + 1
		for j < len(r) && strings.ContainsRune(`"'”’)»`, r[j]) {
			j++
		}
		if j+1 >= len(r) {
			break
		}
		next := r[j+1]
		if r[j] != ' ' || !(unicode.IsUpper(next) || unicode.IsDigit(next) || next == '¿' || next == '¡') {
			continue
		}
		if c == '.' {
			k := i
			for k > 0 && r[k-1] != ' ' && r[k-1] != '(' {
				k--
			}
			word := string(r[k:i])
			if abbreviations[strings.ToLower(word)] || (len([]rune(word)) == 1 && unicode.IsUpper([]rune(word)[0])) {
				continue
			}
		}
		return string(r[:j])
	}
	return s
}

// truncate deja s en max caracteres como mucho, cortando entre palabras y marcando el corte.
func truncate(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	cut := r[:max-1]
	if r[max-1] != ' ' {
		for i := len(cut) - 1; i > max/2; i-- {
			if cut[i] == ' ' {
				cut = cut[:i]
				break
			}
		}
	}
	return strings.TrimRight(string(cut), " ,;:.-(") + "…"
}

// ---------- la imagen ----------

// badgeHosts sirven insignias, contadores, avatares y botones: nada que represente al proyecto.
var badgeHosts = []string{
	"shields.io", "badgen.net", "badge.fury.io", "badges.gitter.im", "codecov.io", "coveralls.io", "travis-ci.org", "travis-ci.com",
	"circleci.com", "goreportcard.com", "pkg.go.dev", "godoc.org", "ci.appveyor.com", "snyk.io", "codacy.com", "sonarcloud.io",
	"deepsource.io", "deepsource.com", "forthebadge.com", "contrib.rocks", "star-history.com", "opencollective.com",
	"herokucdn.com", "colab.research.google.com", "avatars.githubusercontent.com", "github-readme-stats.vercel.app",
	"komarev.com", "liberapay.com", "ko-fi.com", "buymeacoffee.com", "paypalobjects.com", "bestpractices.dev",
	"bestpractices.coreinfrastructure.org", "securityscorecards.dev", "scorecard.dev", "discord.com", "discordapp.com",
}

var (
	badgeName = regexp.MustCompile(`(?i)(^|[/_.\-])(badges?|shields?|buttons?|sponsors?|donate|backers?)([/_.\-]|$)`)
	iconName  = regexp.MustCompile(`(?i)(^|[_.\-])(icon|icons|favicon|avatar|emoji|apple-touch-icon)([_.\-]|$)`)
)

type imgRef struct {
	Src, Alt      string
	Width, Height int // los atributos, si son números; 0 si no
}

func images(n *html.Node, out *[]imgRef) {
	if n.Type == html.ElementNode {
		switch n.Data {
		case "pre", "code", "script", "style":
			return
		case "img":
			var ref imgRef
			for _, a := range n.Attr {
				switch a.Key {
				case "src":
					ref.Src = strings.TrimSpace(a.Val)
				case "alt":
					ref.Alt = a.Val
				case "width":
					ref.Width = pixels(a.Val)
				case "height":
					ref.Height = pixels(a.Val)
				}
			}
			if ref.Src != "" {
				*out = append(*out, ref)
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		images(c, out)
	}
}

// pixels lee «240» o «240px»; un porcentaje u otra unidad no dice el tamaño.
func pixels(v string) int {
	n, err := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(v), "px"), 64)
	if err != nil || n <= 0 || n > 1e6 {
		return 0
	}
	return max(int(n), 1)
}

func pickImage(refs []imgRef, dir string, open func(string) ([]byte, error)) string {
	tries := 0
	for _, ref := range refs {
		if (ref.Width > 0 && ref.Width < 200) || (ref.Height > 0 && ref.Height < 100) {
			continue
		}
		raw := ref.Src
		if strings.HasPrefix(raw, "//") {
			raw = "https:" + raw
		}
		u, err := url.Parse(raw)
		if err != nil || strings.Contains(u.Fragment, "gh-dark-mode-only") {
			continue
		}
		switch {
		case u.Scheme == "https" && u.Host != "" && u.User == nil:
			if len(raw) <= 2048 && !isBadgeURL(u) && (ref.Width >= minImageW || !strings.Contains(strings.ToLower(path.Base(u.Path)), "logo")) {
				return raw
			}
		case u.Scheme == "" && u.Host == "":
			name := repoPath(dir, u.Path)
			if name == "" || badgeName.MatchString(name) || iconName.MatchString(path.Base(name)) || !imageExt(name) || open == nil || tries >= maxImageTries {
				continue
			}
			tries++
			if b, err := open(name); err == nil && bigEnough(name, b) {
				return name
			}
		}
	}
	return ""
}

func isBadgeURL(u *url.URL) bool {
	host := strings.ToLower(u.Hostname())
	for _, h := range badgeHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return badgeName.MatchString(u.Path) || iconName.MatchString(path.Base(u.Path))
}

// repoPath resuelve una ruta del README dentro del repositorio; «» si se sale o no nombra un archivo.
func repoPath(dir, p string) string {
	if p == "" || strings.ContainsAny(p, "\\\x00") {
		return ""
	}
	var joined string
	if strings.HasPrefix(p, "/") {
		joined = path.Clean(strings.TrimPrefix(p, "/"))
	} else {
		joined = path.Join(dir, p)
	}
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") || len(joined) > 1024 {
		return ""
	}
	return joined
}

func imageExt(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg":
		return true
	}
	return false
}

// bigEnough dice si la imagen tiene tamaño de portada y no de icono o insignia. El tipo lo decide el contenido.
func bigEnough(name string, b []byte) bool {
	if strings.ToLower(path.Ext(name)) == ".svg" {
		return svgBigEnough(b)
	}
	w, h, _, ok := imaging.HeaderSize(b)
	if !ok {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			return false
		}
		w, h = cfg.Width, cfg.Height
	}
	return w >= minImageW && h >= minImageH
}

// svgBigEnough mira el elemento <svg>: con medidas en píxeles valen las mismas que para las demás imágenes; solo con
// viewBox (se estira a cualquier tamaño) se descartan la forma de insignia (baja o muy alargada) y la de icono.
func svgBigEnough(b []byte) bool {
	d := xml.NewDecoder(io.LimitReader(bytes.NewReader(b), 64<<10))
	d.Strict = false
	for {
		tok, err := d.Token()
		if err != nil {
			return false
		}
		el, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if el.Name.Local != "svg" {
			return false
		}
		var w, h, vw, vh int
		for _, a := range el.Attr {
			switch a.Name.Local {
			case "width":
				w = pixels(a.Value)
			case "height":
				h = pixels(a.Value)
			case "viewBox":
				if f := strings.Fields(strings.ReplaceAll(a.Value, ",", " ")); len(f) == 4 {
					vw, vh = pixels(f[2]), pixels(f[3])
				}
			}
		}
		switch {
		case w > 0 && h > 0:
			return w >= minImageW && h >= minImageH
		case w > 0 && w < minImageW, h > 0 && h < minImageH:
			return false
		case vw > 0 && vh > 0:
			return vw >= 100 && vh >= 60 && vw <= 6*vh
		}
		return true
	}
}
