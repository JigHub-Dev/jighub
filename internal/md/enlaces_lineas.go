package md

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Un enlace suelto a líneas sin `@N` (`…/archivo/ruta#L3-L9`) se fija al escribirlo: queda `…/archivo/@N/ruta#L3-L9`, que ya no
// cambia de contenido (docs/diseno/CITAS-DE-CODIGO.md). Solo se toca lo que la página enseñaría como cita: la dirección escrita
// suelta, fuera del código y de `[palabras](url)`.

// maxPins son los enlaces que se fijan por texto: cada uno pregunta por un proyecto y su punta.
const maxPins = 10

var (
	lineLinkTail = `/([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)/archivo/([^\s<>"'#?` + "`" + `]+)(#L[1-9]\d{0,6}(?:-L?[1-9]\d{0,6})?)`
	lineLinkRef  = regexp.MustCompile(`^([a-z0-9][a-z0-9._~-]{0,63})@(tip|[0-9]+)$`) // como trunkRefRE de la web
	refDefine    = regexp.MustCompile(`^[ \t>]*\[[^\]]*\]:[ \t]*<?$`)
)

type lineLink struct {
	from, to   int // del enlace en el texto
	org, proj  string
	trunk      string // "" es principal
	trunkSeg   string // el tronco como está escrito
	tx         uint64 // 0 si no está fijado
	path, frag string
	prefix     string // hasta `/archivo/`, incluido
}

func (l lineLink) key() string {
	return strings.ToLower(l.org+"/"+l.proj) + " " + l.trunk + " " + l.path + l.frag
}

func (l lineLink) pinned(tx uint64) string {
	seg := l.trunkSeg + "@" + strconv.FormatUint(tx, 10)
	return l.prefix + seg + "/" + l.path + l.frag
}

// PinLineLinks fija los enlaces sueltos a líneas de src que no llevan `@N`. tip dice la punta del proyecto y tronco ("" es
// principal) o que no se sabe (o que quien escribe no lo puede leer): entonces el enlace queda como está. old es el texto que se
// reemplaza: lo que ya estaba suelto allí no se toca, y lo que ya estaba fijado conserva su @N aunque se vuelva a mandar sin él.
func PinLineLinks(src, old string, tip func(org, project, trunk string) (uint64, bool)) string {
	o := origin.Load()
	if o == nil || !strings.Contains(src, "/archivo/") {
		return src
	}
	re := regexp.MustCompile(`(?i:` + regexp.QuoteMeta(*o) + `)` + lineLinkTail)
	before, loose := map[string]uint64{}, map[string]bool{}
	for _, l := range bareLineLinks(old, re) {
		if l.tx == 0 {
			loose[l.key()] = true
		} else if _, ok := before[l.key()]; !ok {
			before[l.key()] = l.tx
		}
	}
	var out strings.Builder
	last, asked := 0, 0
	tips := map[string]uint64{}
	for _, l := range bareLineLinks(src, re) {
		if l.tx != 0 || loose[l.key()] {
			continue
		}
		tx, ok := before[l.key()]
		if !ok {
			k := strings.ToLower(l.org+"/"+l.proj) + " " + l.trunk
			var seen bool
			if tx, seen = tips[k]; !seen {
				if asked >= maxPins || tip == nil {
					continue
				}
				asked++
				if n, good := tip(l.org, l.proj, l.trunk); good {
					tx = n
				}
				tips[k] = tx
			}
		}
		if tx == 0 {
			continue
		}
		out.WriteString(src[last:l.from])
		out.WriteString(l.pinned(tx))
		last = l.to
	}
	if last == 0 {
		return src
	}
	out.WriteString(src[last:])
	return out.String()
}

// bareLineLinks son los enlaces a líneas escritos sueltos, con o sin `@N`, por orden.
func bareLineLinks(src string, re *regexp.Regexp) []lineLink {
	var out []lineLink
	for _, span := range proseSpans(src) {
		part := src[span[0]:span[1]]
		code := codeSpans(part)
		for _, m := range re.FindAllStringSubmatchIndex(part, -1) {
			from, to := m[0], m[1]
			if inSpans(code, from) || !bareStart(part, from) || !bareEnd(part, to) {
				continue
			}
			l := lineLink{from: span[0] + from, to: span[0] + to, org: part[m[2]:m[3]], proj: part[m[4]:m[5]], frag: part[m[8]:m[9]],
				prefix: part[from:m[6]]}
			rest := part[m[6]:m[7]]
			first, after, more := strings.Cut(rest, "/")
			plain, err := url.PathUnescape(first)
			if err != nil {
				continue
			}
			switch ref := lineLinkRef.FindStringSubmatch(plain); {
			case strings.HasPrefix(plain, "@"): // ya fijado, o un marcador (`@verde`), que no se toca
				n, err := strconv.ParseUint(plain[1:], 10, 64)
				if err != nil || n == 0 || !more {
					continue
				}
				l.tx, l.path = n, after
			case ref != nil:
				if !more {
					continue
				}
				l.trunk, l.path = strings.ReplaceAll(ref[1], "~", "/"), after
				l.trunkSeg, _, _ = strings.Cut(first, "@")
				if l.trunkSeg == first { // la arroba venía escapada
					l.trunkSeg = ref[1]
				}
				if ref[2] != "tip" {
					n, err := strconv.ParseUint(ref[2], 10, 64)
					if err != nil || n == 0 {
						continue
					}
					l.tx = n
				}
			default:
				l.path = rest
			}
			if l.path != "" {
				out = append(out, l)
			}
		}
	}
	return out
}

// bareStart: antes de la dirección no hay nada que la haga parte de otra cosa (un `[palabras](url)`, un atributo, otra URL).
func bareStart(s string, i int) bool {
	line := s[strings.LastIndexByte(s[:i], '\n')+1 : i]
	if refDefine.MatchString(line) {
		return false
	}
	if i == 0 {
		return true
	}
	switch s[i-1] {
	case ' ', '\t', '\n', '\r', '*', '_', '~', '|', '>':
		return true
	case '<', '(':
		return i < 2 || s[i-2] != ']' && s[i-2] != '('
	}
	return false
}

// bareEnd: el fragmento acaba ahí; puede seguirle puntuación, no más dirección.
func bareEnd(s string, i int) bool {
	for ; i < len(s); i++ {
		switch s[i] {
		case ' ', '\t', '\n', '\r', '<', '>', '|':
			return true
		case '.', ',', ';', ':', '!', '?', ')', ']', '*', '_', '~', '"', '\'':
		default:
			return false
		}
	}
	return true
}

// proseSpans son los tramos del texto que no son un bloque de código. Ante la duda (una línea sangrada tras una en blanco) se
// toma por código: ese enlace queda como se escribió.
func proseSpans(src string) [][2]int {
	var out [][2]int
	start, at := -1, 0
	fence := ""
	blank, indented, pre := true, false, false
	flush := func(end int) {
		if start >= 0 {
			out = append(out, [2]int{start, end})
			start = -1
		}
	}
	for _, line := range strings.SplitAfter(src, "\n") {
		from := at
		at += len(line)
		inner := strings.TrimLeft(line, " \t>")
		trimmed := strings.TrimSpace(inner)
		item := inner
		if len(item) > 1 && strings.IndexByte("-*+", item[0]) >= 0 && (item[1] == ' ' || item[1] == '\t') {
			item = strings.TrimLeft(item[2:], " \t")
		}
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			blank = false
			continue
		}
		if n := fenceLen(item); n > 0 {
			flush(from)
			fence, blank = item[:n], false
			continue
		}
		low := strings.ToLower(line)
		if pre || strings.Contains(low, "<pre") {
			flush(from)
			pre, blank = !strings.Contains(low, "</pre"), false
			continue
		}
		if trimmed == "" {
			flush(from)
			blank = true
			continue
		}
		deep := strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")
		if deep && (blank || indented) && item == inner {
			flush(from)
			indented, blank = true, false
			continue
		}
		indented, blank = false, false
		if start < 0 {
			start = from
		}
	}
	flush(at)
	return out
}

// fenceLen es lo que mide la valla (``` o ~~~) con la que empieza la línea; 0 si no empieza ninguna.
func fenceLen(s string) int {
	if len(s) < 3 || s[0] != '`' && s[0] != '~' {
		return 0
	}
	n := 1
	for n < len(s) && s[n] == s[0] {
		n++
	}
	if n < 3 || s[0] == '`' && strings.IndexByte(s[n:], '`') >= 0 {
		return 0
	}
	return n
}

// codeSpans son los tramos entre tildes invertidas de un párrafo: una tanda abre y la siguiente igual de larga cierra.
func codeSpans(s string) [][2]int {
	type run struct{ at, n int }
	var runs []run
	for i := 0; i < len(s); i++ {
		if s[i] != '`' {
			continue
		}
		j := i + 1
		for j < len(s) && s[j] == '`' {
			j++
		}
		runs = append(runs, run{i, j - i})
		i = j - 1
	}
	next := make([]int, len(runs)) // la siguiente tanda igual de larga, o 0
	last := map[int]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		next[i] = last[runs[i].n]
		last[runs[i].n] = i
	}
	var out [][2]int
	for i := 0; i < len(runs); i++ {
		if j := next[i]; j > 0 {
			out = append(out, [2]int{runs[i].at, runs[j].at + runs[j].n})
			i = j
		}
	}
	return out
}

func inSpans(spans [][2]int, i int) bool {
	lo, hi := 0, len(spans)
	for lo < hi {
		m := (lo + hi) / 2
		if spans[m][1] <= i {
			lo = m + 1
		} else {
			hi = m
		}
	}
	return lo < len(spans) && spans[lo][0] <= i
}
