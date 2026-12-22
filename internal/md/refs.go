package md

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// TokenKind es el tipo de referencia que el markdown de una conversación puede llevar.
type TokenKind int

const (
	// TokLand es `@12` o `proyecto@12`: un cambio (land) del tronco.
	TokLand TokenKind = iota + 1
	// TokItem es `#12` o `proyecto#12`: un issue o una propuesta (comparten numeración, como en GitHub).
	TokItem
	// TokMention es `@usuario` o `@agente`.
	TokMention
	// TokMarker es un marcador del tronco que se escribe con arroba (`@verde`): no es una mención.
	TokMarker
)

// Token es una referencia encontrada en un texto. Project vacío significa «el mismo proyecto». Org solo viene en la forma
// `org/proyecto#12`, que nombra la organización de forma explícita: es la propia o no se enlaza (no hay referencias entre
// organizaciones).
type Token struct {
	Kind    TokenKind
	Org     string
	Project string
	Num     uint64
	Name    string // en menciones y marcadores, en minúsculas
	// Team es el equipo de `@org/equipo`, en minúsculas; Name es entonces la organización. El texto se pinta igual que sin él.
	Team string
	Raw  string // el texto tal como se escribió
	// Quoted: solo sale dentro de una cita (`> …`). Se pinta y enlaza igual, pero una mención citada no avisa otra vez.
	Quoted bool
}

// Qualifier es el proyecto de la referencia tal como se escribió: `proyecto`, `org/proyecto` o vacío (el mismo proyecto).
// Es lo que el Linker recibe como `project`.
func (t Token) Qualifier() string {
	if t.Org != "" {
		return t.Org + "/" + t.Project
	}
	return t.Project
}

// Key identifica el token para deduplicar: dos `@12` del mismo texto son una sola referencia.
func (t Token) Key() string {
	switch t.Kind {
	case TokLand:
		return "land:" + t.Qualifier() + ":" + itoa(t.Num)
	case TokItem:
		return "item:" + t.Qualifier() + ":" + itoa(t.Num)
	}
	if t.Team != "" {
		return "mention:" + t.Name + "/" + t.Team
	}
	return "mention:" + t.Name
}

func itoa(n uint64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// Linker decide a dónde apunta cada referencia. Devolver ok=false deja el texto tal cual, sin enlace (la referencia no
// existe, o quien renderiza no la puede ver). Mention devuelve ok=true para quien existe; con href vacío se pinta como
// mención sin enlace.
//
// En `project` va lo escrito antes de la marca: vacío, `proyecto` u `org/proyecto` (Token.Qualifier).
type Linker interface {
	Land(project string, tx uint64) (href, title string, ok bool)
	Item(project string, n uint64) (href, title string, ok bool)
	Mention(name string) (href string, ok bool)
}

// markers son los marcadores del tronco que jig pone solo; `@verde` no es una mención a nadie.
var markers = map[string]bool{"verde": true, "verde-completo": true}

func isMarker(name string) bool { return markers[name] }

func isWord(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c >= 0x80
}

func isSlugChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-'
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// scan encuentra las referencias de un texto plano. Devuelve cada una con su posición [desde, hasta).
type hit struct {
	tok        Token
	from, to   int
	hasProject bool
}

// orgPrefix mira si antes del slug de proyecto (que empieza en start) hay `org/`. Devuelve la organización y dónde empieza.
func orgPrefix(s string, start int) (org string, from int, ok bool) {
	if start < 2 || s[start-1] != '/' {
		return "", 0, false
	}
	o := start - 1
	os := o
	for os > 0 && isSlugChar(s[os-1]) {
		os--
	}
	if os == o || !isAlnum(s[os]) || !isAlnum(s[o-1]) {
		return "", 0, false
	}
	if os > 0 && (isWord(s[os-1]) || strings.IndexByte("@/#&:", s[os-1]) >= 0) {
		return "", 0, false
	}
	return s[os:o], os, true
}

func scan(s string) []hit {
	var out []hit
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '@' && c != '#' {
			continue
		}
		// Prefijo de proyecto: slug pegado a la marca.
		start := i
		for start > 0 && isSlugChar(s[start-1]) {
			start--
		}
		project, org := "", ""
		from := i
		if start < i {
			slug := s[start:i]
			// El slug debe empezar y terminar en alfanumérico, y lo que lo precede no puede ser parte de otra palabra o ruta.
			if !isAlnum(slug[0]) || !isAlnum(slug[len(slug)-1]) {
				continue
			}
			if o, os, ok := orgPrefix(s, start); ok {
				org, start = o, os // `org/proyecto#12`
			} else if start > 0 && (isWord(s[start-1]) || strings.IndexByte("@/#&:", s[start-1]) >= 0) {
				continue
			}
			if i+1 >= len(s) || !isDigit(s[i+1]) {
				continue // `ana@correo.com`: no es una referencia
			}
			project = slug
			from = start
		} else if i > 0 && (isWord(s[i-1]) || strings.IndexByte("@/#&:", s[i-1]) >= 0) {
			continue
		}
		j := i + 1
		for j < len(s) && isDigit(s[j]) {
			j++
		}
		if j > i+1 {
			// Número: no puede seguir una letra ni `.dígito` (versiones como 1.2).
			if j < len(s) && (isWord(s[j]) || (s[j] == '.' && j+1 < len(s) && isDigit(s[j+1]))) {
				continue
			}
			n := parseUint(s[i+1 : j])
			if n == 0 {
				continue
			}
			kind := TokLand
			if c == '#' {
				kind = TokItem
			}
			out = append(out, hit{tok: Token{Kind: kind, Org: org, Project: project, Num: n, Raw: s[from:j]}, from: from, to: j, hasProject: project != ""})
			i = j - 1
			continue
		}
		if c == '#' || project != "" {
			continue
		}
		// Mención: @nombre (letras, números y guion; entre 2 y 39 caracteres, como un handle).
		for j < len(s) && (isAlnum(s[j]) || s[j] == '-') {
			j++
		}
		name := strings.ToLower(strings.TrimRight(s[i+1:j], "-"))
		j = i + 1 + len(name)
		if len(name) < 2 || len(name) > 39 || !isAlnum(name[0]) {
			continue
		}
		if j < len(s) && (isWord(s[j]) || (s[j] == '.' && j+1 < len(s) && isWord(s[j+1]))) {
			continue
		}
		k := TokMention
		if isMarker(name) {
			k = TokMarker
		}
		team := ""
		if k == TokMention {
			team = teamAfter(s, j)
		}
		out = append(out, hit{tok: Token{Kind: k, Name: name, Team: team, Raw: s[i:j]}, from: i, to: j})
		i = j - 1
	}
	return out
}

// teamAfter lee el `/equipo` que puede seguir a `@org` en la posición i. Lo que sigue siendo ruta (`@org/equipo/x`,
// `@org/archivo.go`) no nombra un equipo.
func teamAfter(s string, i int) string {
	if i+1 >= len(s) || s[i] != '/' || !isAlnum(s[i+1]) {
		return ""
	}
	j := i + 1
	for j < len(s) && (isAlnum(s[j]) || s[j] == '-') {
		j++
	}
	slug := strings.ToLower(strings.TrimRight(s[i+1:j], "-"))
	j = i + 1 + len(slug)
	if len(slug) > 39 || j < len(s) && (isWord(s[j]) || s[j] == '/' || s[j] == '.' && j+1 < len(s) && isWord(s[j+1])) {
		return ""
	}
	return slug
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func parseUint(s string) uint64 {
	if len(s) > 12 {
		return 0
	}
	var n uint64
	for i := 0; i < len(s); i++ {
		n = n*10 + uint64(s[i]-'0')
	}
	return n
}

// ---------- nodo y transformador de goldmark ----------

var kindRef = ast.NewNodeKind("JighubRef")

// refNode es una referencia ya resuelta dentro del árbol.
type refNode struct {
	ast.BaseInline
	tok   Token
	href  string
	title string
	known bool // una mención a alguien que existe aunque no haya página a la que enlazar
}

func (n *refNode) Kind() ast.NodeKind            { return kindRef }
func (n *refNode) Dump(source []byte, level int) { ast.DumpHelper(n, source, level, nil, nil) }

// keyEsc recoge las posiciones de las referencias que Neutralize debe escapar; keyQual, las de las referencias sin proyecto
// (`#12`, `@7`) delante de las que Qualify pone el proyecto.
var keyEsc = parser.NewContextKey()
var keyQual = parser.NewContextKey()
var keyWhere = parser.NewContextKey() // Locate (ubicar.go)

// escapedAt dice si el carácter en pos va precedido de una barra invertida que lo escapa (un número impar de barras).
func escapedAt(src []byte, pos int) bool {
	n := 0
	for i := pos - 1; i >= 0 && src[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// inQuote dice si n está dentro de una cita. Las alertas (`> [!NOTE]`) ya no lo son aquí: su transformador pasa antes.
func inQuote(n ast.Node) bool {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Kind() == ast.KindBlockquote {
			return true
		}
	}
	return false
}

type refTransformer struct{}

func (refTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	var linker Linker
	if l, ok := pc.Get(keyLinker).(Linker); ok {
		linker = l
	}
	var toks *[]Token
	if t, ok := pc.Get(keyTokens).(*[]Token); ok {
		toks = t
	}
	esc, _ := pc.Get(keyEsc).(*[]int)
	qual, _ := pc.Get(keyQual).(*[]int)
	where, _ := pc.Get(keyWhere).(*[]Located)
	src := reader.Source()
	var texts []*ast.Text
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindLink, ast.KindAutoLink, ast.KindImage, ast.KindCodeSpan:
			return ast.WalkSkipChildren, nil
		case ast.KindText:
			texts = append(texts, n.(*ast.Text))
		}
		return ast.WalkContinue, nil
	})
	for _, t := range texts {
		seg := t.Segment
		hits := scan(string(seg.Value(src)))
		if len(hits) == 0 {
			continue
		}
		parent := t.Parent()
		quoted := inQuote(t)
		prev := 0
		after := ast.Node(t)
		cut := func(a, b int) {
			if b > a {
				nt := ast.NewTextSegment(text.NewSegment(seg.Start+a, seg.Start+b))
				parent.InsertAfter(parent, after, nt)
				after = nt
			}
		}
		for _, h := range hits {
			// `\#12` y `\@ana` son texto: la barra escapa la referencia y no se pinta.
			if h.from > 0 && escapedAt(src, seg.Start+h.from) {
				cut(prev, h.from-1)
				prev = h.from
				continue
			}
			if toks != nil {
				tok := h.tok
				tok.Quoted = quoted
				*toks = append(*toks, tok)
			}
			if esc != nil {
				*esc = append(*esc, seg.Start+h.from)
			}
			if where != nil {
				*where = append(*where, Located{At: seg.Start + h.from, Token: h.tok})
			}
			if qual != nil && h.tok.Project == "" && (h.tok.Kind == TokLand || h.tok.Kind == TokItem) {
				*qual = append(*qual, seg.Start+h.from)
			}
			cut(prev, h.from)
			rn := &refNode{tok: h.tok}
			if linker != nil {
				switch h.tok.Kind {
				case TokLand:
					rn.href, rn.title, _ = linker.Land(h.tok.Qualifier(), h.tok.Num)
				case TokItem:
					rn.href, rn.title, _ = linker.Item(h.tok.Qualifier(), h.tok.Num)
				case TokMention:
					rn.href, rn.known = linker.Mention(h.tok.Name)
				}
			}
			parent.InsertAfter(parent, after, rn)
			after = rn
			prev = h.to
		}
		cut(prev, seg.Len())
		// El texto original queda reemplazado por los trozos y las referencias; conserva el salto de línea que cerraba el segmento.
		soft, hard := t.SoftLineBreak(), t.HardLineBreak()
		parent.RemoveChild(parent, t)
		if last, ok := after.(*ast.Text); ok {
			last.SetSoftLineBreak(soft)
			last.SetHardLineBreak(hard)
		} else if soft || hard {
			nt := ast.NewTextSegment(text.NewSegment(seg.Stop, seg.Stop))
			nt.SetSoftLineBreak(soft)
			nt.SetHardLineBreak(hard)
			parent.InsertAfter(parent, after, nt)
		}
	}
}

type refRenderer struct{}

func (refRenderer) RegisterFuncs(r renderer.NodeRendererFuncRegisterer) {
	r.Register(kindRef, renderRef)
}

func renderRef(w util.BufWriter, source []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	rn := n.(*refNode)
	raw := util.EscapeHTML([]byte(rn.tok.Raw))
	class := "ref"
	switch rn.tok.Kind {
	case TokLand:
		class += " ref-land"
	case TokItem:
		class += " ref-item"
	case TokMention:
		class += " ref-mencion"
	case TokMarker:
		class += " ref-marcador"
	}
	switch {
	case rn.href != "":
		_, _ = w.WriteString(`<a class="` + class + `" href="`)
		_, _ = w.Write(util.EscapeHTML([]byte(rn.href)))
		_, _ = w.WriteString(`"`)
		if rn.title != "" {
			_, _ = w.WriteString(` title="`)
			_, _ = w.Write(util.EscapeHTML([]byte(rn.title)))
			_, _ = w.WriteString(`"`)
		}
		_, _ = w.WriteString(`>`)
		_, _ = w.Write(raw)
		_, _ = w.WriteString(`</a>`)
	case rn.tok.Kind == TokMarker || (rn.tok.Kind == TokMention && rn.known):
		_, _ = w.WriteString(`<span class="` + class + `">`)
		_, _ = w.Write(raw)
		_, _ = w.WriteString(`</span>`)
	default:
		_, _ = w.Write(raw)
	}
	return ast.WalkContinue, nil
}

type refExtension struct{}

func (refExtension) Extend(m goldmark.Markdown) {
	m.Parser().AddOptions(parser.WithASTTransformers(util.Prioritized(refTransformer{}, 900), util.Prioritized(demoteHeadings{}, 50)))
	m.Renderer().AddOptions(renderer.WithNodeRenderers(util.Prioritized(refRenderer{}, 900)))
}

// parseRich analiza sin pintar: las referencias se recogen en las transformaciones del árbol, con key en su contexto. Lo
// que no cabe por hondura sale como texto, sin referencias.
func parseRich(src []byte, key parser.ContextKey, value any) {
	parseCapped(rich.Parser(), src, func() parser.Context {
		pc := parser.NewContext()
		pc.Set(key, value)
		return pc
	})
}

// maxTextRefs son las referencias distintas a cambios, issues y propuestas que cuentan en un texto: cada una son consultas a la
// base. Las que pasen se quedan como texto. Las menciones no cuentan: se consultan en lote.
const maxTextRefs = 100

// tokensHere es Tokens en este proceso (ver aparte.go).
func tokensHere(src []byte) ([]Token, error) {
	var toks []Token
	if read, err := study(src, func() { parseRich(src, keyTokens, &toks) }); !read {
		return nil, err
	}
	seen := map[string]int{} // posición en out; -1, no entró
	var out []Token
	numbered := 0
	for _, t := range toks {
		if t.Kind == TokMarker {
			continue
		}
		k := t.Key()
		if i, ok := seen[k]; ok {
			if i >= 0 && !t.Quoted { // una vez fuera de una cita basta para que no cuente como citada
				out[i].Quoted = false
			}
			continue
		}
		seen[k] = -1
		if t.Kind == TokLand || t.Kind == TokItem {
			if numbered == maxTextRefs {
				continue
			}
			numbered++
		}
		seen[k] = len(out)
		out = append(out, t)
	}
	return out, nil
}

// neutralizeHere es Neutralize en este proceso (ver aparte.go).
func neutralizeHere(src string) (string, error) {
	var at []int
	// Lo que pasa de los topes tampoco se pinta: sale como texto, sin enlaces.
	if read, err := study([]byte(src), func() { parseRich([]byte(src), keyEsc, &at) }); !read || len(at) == 0 {
		return src, err
	}
	sort.Ints(at)
	var b strings.Builder
	prev := 0
	for _, pos := range at {
		if pos < prev || pos > len(src) {
			continue
		}
		b.WriteString(src[prev:pos])
		b.WriteByte('\\')
		prev = pos
	}
	b.WriteString(src[prev:])
	return b.String(), nil
}

// qualifyHere es Qualify en este proceso (ver aparte.go).
func qualifyHere(src, project string) (string, error) {
	var at []int
	if read, err := study([]byte(src), func() { parseRich([]byte(src), keyQual, &at) }); !read || len(at) == 0 {
		return src, err
	}
	sort.Ints(at)
	var b strings.Builder
	prev := 0
	for _, pos := range at {
		if pos < prev || pos > len(src) {
			continue
		}
		b.WriteString(src[prev:pos])
		b.WriteString(project)
		prev = pos
	}
	b.WriteString(src[prev:])
	return b.String(), nil
}

// Excerpt es un resumen de una sola línea de un markdown, para avisos y listas.
func Excerpt(src string, max int) string {
	s := strings.Join(strings.Fields(src), " ")
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max-1])) + "…"
}
