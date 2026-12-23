package md

// Referencias automáticas de un proyecto (docs/diseno/referencias-automaticas.md): un prefijo («JIRA-») seguido de un número
// se pinta como enlace a la plantilla del proyecto, con `<num>` cambiado por el número. jighub nunca pide esa dirección: solo
// la escribe en la página.

import (
	"context"
	"errors"
	stdhtml "html"
	"net/url"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/campoerr"
)

const (
	// MaxAutolinks son las referencias automáticas que puede tener un proyecto.
	MaxAutolinks = 20
	// MaxOrgAutolinks son las que puede tener una organización, para todos sus proyectos.
	MaxOrgAutolinks = 20
	// maxUsableAutolinks son las que se pintan en un texto: las del proyecto y las de su organización.
	maxUsableAutolinks = MaxAutolinks + MaxOrgAutolinks
	// MaxAutolinkPrefix y MaxAutolinkURL son los largos máximos del prefijo y de la plantilla.
	MaxAutolinkPrefix = 20
	MaxAutolinkURL    = 500
	// maxAutolinked son los enlaces que se ponen en un texto: cada uno escribe la plantilla entera, y sin tope unos pocos
	// bytes de texto darían cientos de HTML. Los que pasen se quedan como texto.
	maxAutolinked = 200
	// maxAutolinkDigits es el número más largo que se enlaza.
	maxAutolinkDigits = 18
)

// autolinkNum es el hueco del número en una plantilla.
const autolinkNum = "<num>"

// Autolink es una referencia automática de un proyecto.
type Autolink struct{ Prefix, URL string }

// Autolinker es el Linker que además sabe las referencias automáticas del proyecto en el que se escribe.
type Autolinker interface{ Autolinks() []Autolink }

// CheckAutolink dice por qué no vale una referencia automática; nil si vale. Lo comprueba quien la guarda y, otra vez, quien
// la pinta.
func CheckAutolink(prefix, tmpl string) error {
	if err := checkAutolinkPrefix(prefix); err != nil {
		return campoerr.Con(err, campoerr.Dato{Field: "prefix", Expected: "empieza por letra, sigue con letras sin tilde, números, - o _, y no acaba en número", Min: 2, Max: MaxAutolinkPrefix})
	}
	return campoerr.Con(checkAutolinkURL(tmpl), campoerr.Dato{Field: "url_template", Expected: "https:// o http:// con <num> en la ruta o los parámetros, en ASCII y sin usuario", Max: MaxAutolinkURL})
}

func checkAutolinkPrefix(prefix string) error {
	bad := errors.New("El prefijo lleva de 2 a 20 caracteres: letras sin tilde, números, guion o guion bajo. Empieza por una letra y no acaba en número, como JIRA-.")
	if len(prefix) < 2 || len(prefix) > MaxAutolinkPrefix || !isLetter(prefix[0]) || isDigit(prefix[len(prefix)-1]) {
		return bad
	}
	for i := 0; i < len(prefix); i++ {
		if c := prefix[i]; !isAlnum(c) && c != '-' && c != '_' {
			return bad
		}
	}
	return nil
}

func checkAutolinkURL(tmpl string) error {
	if len(tmpl) > MaxAutolinkURL {
		return errors.New("La dirección pasa de 500 caracteres.")
	}
	for i := 0; i < len(tmpl); i++ {
		if c := tmpl[i]; c <= ' ' || c >= 0x7f {
			return errors.New("La dirección no puede llevar espacios, tildes ni otros caracteres fuera de ASCII: escríbelos codificados (%20, por ejemplo).")
		}
	}
	rest, ok := strings.CutPrefix(tmpl, "https://")
	if !ok {
		rest, ok = strings.CutPrefix(tmpl, "http://")
	}
	if !ok {
		return errors.New("La dirección tiene que empezar por https:// o http://.")
	}
	if !strings.Contains(tmpl, autolinkNum) {
		return errors.New("La dirección tiene que llevar <num> donde va el número.")
	}
	authority := rest
	if end := strings.IndexAny(rest, "/?#"); end >= 0 {
		authority = rest[:end]
	}
	if strings.Contains(authority, "@") {
		return errors.New("La dirección no puede llevar usuario ni contraseña.")
	}
	// En el nombre del servidor no entra <num>: el número no puede elegir a qué máquina va el enlace.
	for i := 0; i < len(authority); i++ {
		if c := authority[i]; !isAlnum(c) && !strings.ContainsRune(".-_:[]", rune(c)) {
			return errors.New("El nombre del servidor no es válido; <num> va en la ruta o en los parámetros, no en él.")
		}
	}
	filled := strings.ReplaceAll(tmpl, autolinkNum, "1")
	if strings.ContainsAny(filled, "<>\"'`\\{}|^") {
		return errors.New("La dirección lleva caracteres que no se admiten (comillas, <, >, \\, llaves): escríbelos codificados.")
	}
	u, err := url.Parse(filled)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return errors.New("La dirección no es válida.")
	}
	return nil
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

// MergeAutolinks son las reglas que rigen en un proyecto: las suyas y las de su organización cuyo prefijo no use él. La del
// proyecto gana.
func MergeAutolinks(project, org []Autolink) []Autolink {
	out := slices.Clone(project)
	for _, o := range org {
		if !slices.ContainsFunc(project, func(p Autolink) bool { return strings.EqualFold(p.Prefix, o.Prefix) }) {
			out = append(out, o)
		}
	}
	return out
}

// usableAutolinks deja las que se pueden pintar, con los prefijos más largos primero; como mucho maxUsableAutolinks.
func usableAutolinks(rules []Autolink) []Autolink {
	var out []Autolink
	for _, r := range rules {
		if len(out) == maxUsableAutolinks {
			break
		}
		if CheckAutolink(r.Prefix, r.URL) == nil {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b Autolink) int { return len(b.Prefix) - len(a.Prefix) })
	return out
}

type autoHit struct {
	from, to int
	href     string
}

// joins dice si el carácter pegado a una referencia la vuelve parte de otra palabra.
func joinsWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// findAutolinks encuentra hasta max referencias en un texto plano. rules son las de usableAutolinks. Coste lineal en el
// texto: en cada posición se prueban como mucho maxUsableAutolinks prefijos cortos.
func findAutolinks(s string, rules []Autolink, max int) []autoHit {
	var out []autoHit
	for i := 0; i < len(s) && len(out) < max; i++ {
		if !isLetter(s[i]) {
			continue
		}
		if i > 0 {
			prev, _ := utf8.DecodeLastRuneInString(s[:i])
			if joinsWord(prev) || strings.ContainsRune(`@/#&-.=\`, prev) {
				continue
			}
		}
		// Las mayúsculas dan igual; si dos reglas solo se distinguen en ellas, gana la escrita igual.
		for n := 0; n < 2*len(rules); n++ {
			r, exact := rules[n%len(rules)], n < len(rules)
			head := s[i:min(len(s), i+len(r.Prefix))]
			if exact && head != r.Prefix || !exact && !strings.EqualFold(head, r.Prefix) {
				continue
			}
			j := i + len(r.Prefix)
			k := j
			for k < len(s) && k-j <= maxAutolinkDigits && isDigit(s[k]) {
				k++
			}
			if k == j || k-j > maxAutolinkDigits {
				continue
			}
			if k < len(s) {
				next, _ := utf8.DecodeRuneInString(s[k:])
				if joinsWord(next) || next == '.' && k+1 < len(s) && isDigit(s[k+1]) { // `V-1.2` es una versión
					continue
				}
			}
			out = append(out, autoHit{from: i, to: k, href: strings.ReplaceAll(r.URL, autolinkNum, s[j:k])})
			i = k - 1
			break
		}
	}
	return out
}

// autolinkAttrs van delante del href: las mismas protecciones que cualquier enlace externo de una persona.
const autolinkAttrs = `<a rel="noopener noreferrer nofollow ugc" class="ref ref-externa" href="`

func writeAutolink(w interface{ WriteString(string) (int, error) }, label, href string) {
	_, _ = w.WriteString(autolinkAttrs)
	_, _ = w.WriteString(string(util.EscapeHTML([]byte(href))))
	_, _ = w.WriteString(`">`)
	_, _ = w.WriteString(string(util.EscapeHTML([]byte(label))))
	_, _ = w.WriteString(`</a>`)
}

// AutolinkText es un texto de una línea (un motivo, un título) como HTML seguro, con sus referencias automáticas enlazadas.
// Sin reglas es el texto escapado, igual que lo escribe una plantilla. No va dentro de otro enlace.
func AutolinkText(s string, rules []Autolink) string {
	var hits []autoHit
	if len(rules) > 0 {
		hits = findAutolinks(s, usableAutolinks(rules), maxAutolinked)
	}
	if len(hits) == 0 {
		return stdhtml.EscapeString(s)
	}
	var b strings.Builder
	prev := 0
	for _, h := range hits {
		b.WriteString(stdhtml.EscapeString(s[prev:h.from]))
		writeAutolink(&b, s[h.from:h.to], h.href)
		prev = h.to
	}
	b.WriteString(stdhtml.EscapeString(s[prev:]))
	return b.String()
}

// AutolinkRefs son solo los enlaces de las referencias de un texto, sin repetir y separados por un espacio: para un título o un
// motivo que ya es un enlace, que las pone al lado en vez de dentro. "" si no hay ninguna.
func AutolinkRefs(s string, rules []Autolink) string {
	if len(rules) == 0 {
		return ""
	}
	var b strings.Builder
	seen := map[string]bool{}
	for _, h := range findAutolinks(s, usableAutolinks(rules), maxAutolinked) {
		if seen[h.href] {
			continue
		}
		seen[h.href] = true
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		writeAutolink(&b, s[h.from:h.to], h.href)
	}
	return b.String()
}

// ---------- en el árbol del markdown ----------

var keyAutolinks = parser.NewContextKey()

var kindAutolink = ast.NewNodeKind("JighubAutolink")

type autolinkNode struct {
	ast.BaseInline
	label, href string
}

func (n *autolinkNode) Kind() ast.NodeKind            { return kindAutolink }
func (n *autolinkNode) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

type autolinkTransformer struct{}

func (autolinkTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	rules, _ := pc.Get(keyAutolinks).([]Autolink)
	if len(rules) == 0 {
		return
	}
	if rules = usableAutolinks(rules); len(rules) == 0 {
		return
	}
	src := reader.Source()
	// goldmark parte un mismo texto en varios nodos (en los `_`, por ejemplo): se juntan los seguidos antes de buscar.
	var runs [][]*ast.Text
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindLink, ast.KindAutoLink, ast.KindImage, ast.KindCodeSpan:
			return ast.WalkSkipChildren, nil
		case ast.KindText:
			t := n.(*ast.Text)
			if len(runs) > 0 {
				run := runs[len(runs)-1]
				last := run[len(run)-1]
				if last.NextSibling() == n && last.Segment.Stop == t.Segment.Start && !last.SoftLineBreak() && !last.HardLineBreak() {
					runs[len(runs)-1] = append(run, t)
					return ast.WalkContinue, nil
				}
			}
			runs = append(runs, []*ast.Text{t})
		}
		return ast.WalkContinue, nil
	})
	left := maxAutolinked
	for _, run := range runs {
		if left == 0 {
			return
		}
		from, to := run[0].Segment.Start, run[len(run)-1].Segment.Stop
		if from >= to {
			continue
		}
		s := string(src[from:to])
		hits := findAutolinks(s, rules, left)
		if len(hits) == 0 {
			continue
		}
		left -= len(hits)
		linkRun(run, from, to, s, hits)
	}
}

// linkRun cambia los nodos de run (el texto src[from:to]) por texto y enlaces, con el salto de línea que lo cerraba.
func linkRun(run []*ast.Text, from, to int, s string, hits []autoHit) {
	last := run[len(run)-1]
	parent := last.Parent()
	soft, hard := last.SoftLineBreak(), last.HardLineBreak()
	after := ast.Node(last)
	add := func(n ast.Node) {
		parent.InsertAfter(parent, after, n)
		after = n
	}
	prev := 0
	cut := func(a, b int) {
		if b > a {
			add(ast.NewTextSegment(text.NewSegment(from+a, from+b)))
		}
	}
	for _, h := range hits {
		cut(prev, h.from)
		add(&autolinkNode{label: s[h.from:h.to], href: h.href})
		prev = h.to
	}
	cut(prev, len(s))
	for _, t := range run {
		parent.RemoveChild(parent, t)
	}
	if end, ok := after.(*ast.Text); ok {
		end.SetSoftLineBreak(soft)
		end.SetHardLineBreak(hard)
	} else if soft || hard {
		nt := ast.NewTextSegment(text.NewSegment(to, to))
		nt.SetSoftLineBreak(soft)
		nt.SetHardLineBreak(hard)
		add(nt)
	}
}

type autolinkRenderer struct{}

func (autolinkRenderer) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(kindAutolink, func(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			a := n.(*autolinkNode)
			writeAutolink(w, a.label, a.href)
		}
		return ast.WalkContinue, nil
	})
}

type autolinkExtension struct{}

func (autolinkExtension) Extend(m goldmark.Markdown) {
	// Después de las referencias de jighub (900) y antes de los emoji (950).
	m.Parser().AddOptions(parser.WithASTTransformers(util.Prioritized(autolinkTransformer{}, 920)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(autolinkRenderer{}, 900)))
}

// linked es engine con las referencias automáticas: el de las notas de un cambio en un proyecto que las tiene.
var linked = goldmark.New(
	goldmark.WithExtensions(extension.GFM, noRawHTML{}, autolinkExtension{}),
	goldmark.WithParserOptions(parser.WithAutoHeadingID(), parser.WithASTTransformers(util.Prioritized(demoteHeadings{}, 50))),
	goldmark.WithRendererOptions(html.WithHardWraps()),
)

type autolinkJob struct {
	Env   Env
	Rules []Autolink
}

// RenderAutolinked es Render con las referencias automáticas del proyecto. Sin reglas es exactamente Render.
func RenderAutolinked(ctx context.Context, src []byte, rules []Autolink) (string, error) {
	if len(rules) == 0 {
		return Render(ctx, src)
	}
	job := autolinkJob{env(), rules}
	return painted(ctx, "md.autolinked", src, job, "", func() (string, error) { return renderAutolinkedHere(src, rules) })
}

func renderAutolinkedHere(src []byte, rules []Autolink) (string, error) {
	return bounded(src, "", func() (string, error) {
		out, rest, err := convert(linked, src, "", func() parser.Context {
			pc := parser.NewContext(parser.WithIDs(&ids{used: map[string]int{}}))
			pc.Set(keyAutolinks, rules)
			return pc
		})
		if err != nil {
			return "", err
		}
		return finish(out) + rest, nil
	})
}
