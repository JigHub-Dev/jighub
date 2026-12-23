package marcado

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxSpan    = 2000      // hasta dónde se busca el cierre de un `…` o un **…**
	maxURL     = 2048      // una dirección más larga se queda sin enlace
	maxAdded   = 256 << 10 // lo que suman todas las referencias sustituidas
	maxDepth   = 8         // bloques sangrados uno dentro de otro
	maxCell    = 4 << 10   // lo que junta una celda de AsciiDoc repartida en renglones
	tabColumns = 8
)

var (
	reTarget    = regexp.MustCompile("^\\.\\. _`?([^:`]+)`?:\\s+(\\S+)\\s*$")
	reSubImage  = regexp.MustCompile(`^\.\. \|([^|]+)\|\s+image::\s+(\S+)\s*$`)
	reDirective = regexp.MustCompile(`^\.\. ([A-Za-z][A-Za-z0-9_:-]*)::(?:\s+(.*))?$`)
	reOption    = regexp.MustCompile(`^:([A-Za-z-]+):\s*(.*)$`)
	// El sangrado de una viñeta tiene tope: se repite delante de cada línea de lo que cuelga de ella.
	reBullet = regexp.MustCompile(`^( {0,32})([*+•-]|#\.|\d{1,9}[.)])( +)(.*)$`)
	reField  = regexp.MustCompile("^:([^:`]{1,80}):(?: +(.*))?$")
	reSimple = regexp.MustCompile(`^=+( +=+)+\s*$`)
	reRole   = regexp.MustCompile("^:[A-Za-z][A-Za-z0-9:_.+-]{0,40}:`")
	reLang   = regexp.MustCompile(`^[A-Za-z0-9+#._-]{1,30}$`)
)

var admonitions = map[string]string{
	"note": "NOTE", "seealso": "NOTE", "tip": "TIP", "hint": "TIP", "important": "IMPORTANT",
	"warning": "WARNING", "attention": "WARNING", "caution": "CAUTION", "danger": "CAUTION", "error": "CAUTION",
}

type image struct{ url, target string }

type converter struct {
	out    strings.Builder
	links  map[string]string
	images map[string]image
	added  int
	heads  []string // estilos de título en el orden en que aparecen: su posición es el nivel
}

// sourceLines son las líneas de src en UTF-8 válido, sin marca de orden de bytes ni tabuladores. Una línea de solo blancos
// (también los que no son el espacio) sale vacía: los lectores dan por hecho que una línea con algo se puede consumir, y con
// un « \u00a0» suelto se quedaban dando vueltas sin avanzar.
func sourceLines(src []byte) []string {
	text := strings.ReplaceAll(strings.ToValidUTF8(strings.TrimPrefix(string(src), "\uFEFF"), "\uFFFD"), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\t", strings.Repeat(" ", tabColumns))
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if blank(l) {
			lines[i] = ""
		}
	}
	return lines
}

// FromRST es un reStructuredText como Markdown.
func FromRST(src []byte) []byte {
	return convertir(src, fromRSTHere)
}

func fromRSTHere(src []byte) []byte {
	lines := sourceLines(src)
	c := &converter{links: map[string]string{}, images: map[string]image{}}
	c.collect(lines)
	c.blocks(lines, "", 0)
	return []byte(c.out.String())
}

func key(name string) string { return strings.ToLower(strings.Join(strings.Fields(name), " ")) }

// collect apunta los destinos de los enlaces y las imágenes de sustitución, que pueden ir después de quien los usa.
func (c *converter) collect(lines []string) {
	for i, l := range lines {
		l = strings.TrimRight(l, " ")
		if m := reTarget.FindStringSubmatch(l); m != nil && len(m[2]) <= maxURL {
			c.links[key(m[1])] = m[2]
		} else if m := reSubImage.FindStringSubmatch(l); m != nil && len(m[2]) <= maxURL {
			img := image{url: m[2]}
			for j := i + 1; j < len(lines) && j < i+8 && strings.HasPrefix(lines[j], " "); j++ {
				if o := reOption.FindStringSubmatch(strings.TrimSpace(lines[j])); o != nil && o[1] == "target" && len(o[2]) <= maxURL {
					img.target = o[2]
				}
			}
			c.images[key(m[1])] = img
		}
	}
}

func indent(l string) int { return len(l) - len(strings.TrimLeft(l, " ")) }

func blank(l string) bool { return strings.TrimSpace(l) == "" }

// adornment es el signo de una línea que subraya un título («=====», «-----»), o 0.
func adornment(l string) byte {
	l = strings.TrimRight(l, " ")
	if len(l) < 2 || !strings.ContainsRune("=-~^\"'`*+#:._", rune(l[0])) || strings.Trim(l, l[:1]) != "" {
		return 0
	}
	return l[0]
}

// block son las líneas sangradas (y las en blanco entre ellas) desde from, sin su sangrado común, y dónde terminan.
func block(lines []string, from int) ([]string, int) {
	end, last, common := from, from, -1
	for ; end < len(lines); end++ {
		if blank(lines[end]) {
			continue
		}
		n := indent(lines[end])
		if n == 0 {
			break
		}
		if common < 0 || n < common {
			common = n
		}
		last = end + 1
	}
	var out []string
	for _, l := range lines[from:last] {
		if blank(l) {
			l = ""
		} else {
			l = l[common:]
		}
		out = append(out, l)
	}
	for len(out) > 0 && out[0] == "" {
		out = out[1:]
	}
	return out, max(last, from)
}

func (c *converter) line(prefix, s string) {
	c.out.WriteString(prefix)
	c.out.WriteString(s)
	c.out.WriteByte('\n')
}

// fenced escribe body tal cual, entre una valla que nada de dentro puede cerrar.
func (c *converter) fenced(prefix, lang string, body []string) {
	// Una comilla invertida más que la racha más larga de dentro, contada de una pasada.
	longest := 2
	for _, l := range body {
		run := 0
		for i := 0; i < len(l); i++ {
			if l[i] != '`' {
				run = 0
				continue
			}
			run++
			longest = max(longest, run)
		}
	}
	fence := strings.Repeat("`", longest+1)
	if !reLang.MatchString(lang) {
		lang = ""
	}
	c.line(prefix, "")
	c.line(prefix, fence+lang)
	for _, l := range body {
		c.line(prefix, l)
	}
	c.line(prefix, fence)
	c.line(prefix, "")
}

func (c *converter) blocks(lines []string, prefix string, depth int) {
	if depth > maxDepth {
		c.fenced(prefix, "", lines)
		return
	}
	inList := false
	for i := 0; i < len(lines); {
		l := strings.TrimRight(lines[i], " ")
		switch {
		case l == "":
			c.line(prefix, "")
			i++
		case l == ".." || strings.HasPrefix(l, ".. "):
			i = c.directive(lines, i, prefix, depth)
			inList = false
		case adornment(l) != 0 && i+2 < len(lines) && !blank(lines[i+1]) && adornment(lines[i+2]) == adornment(l): // título con raya arriba y abajo
			c.heading(prefix, "o"+l[:1], strings.TrimSpace(lines[i+1]))
			i += 3
			inList = false
		case indent(l) == 0 && i+1 < len(lines) && adornment(lines[i+1]) != 0 && adornment(l) == 0 &&
			len(strings.TrimRight(lines[i+1], " ")) >= min(utf8.RuneCountInString(l), 4):
			c.heading(prefix, lines[i+1][:1], l)
			i += 2
			inList = false
		case adornment(l) != 0 && len(l) >= 4 && (i+1 >= len(lines) || blank(lines[i+1])):
			c.line(prefix, "")
			c.line(prefix, "---")
			i++
		case strings.HasPrefix(l, "+-") || strings.HasPrefix(l, "+="): // tabla de rejilla
			j := i
			for j < len(lines) && (strings.HasPrefix(lines[j], "+") || strings.HasPrefix(lines[j], "|")) {
				j++
			}
			c.fenced(prefix, "", lines[i:j])
			i = j
		case reSimple.MatchString(l): // tabla simple: hasta la raya que va seguida de un blanco
			j := i + 1
			for j < len(lines) && !(reSimple.MatchString(lines[j]) && (j+1 >= len(lines) || blank(lines[j+1]))) {
				j++
			}
			j = min(j+1, len(lines))
			c.fenced(prefix, "", lines[i:j])
			i = j
		default:
			if m := reBullet.FindStringSubmatch(l); m != nil {
				marker := m[2]
				switch marker {
				case "#.":
					marker = "1."
				case "•":
					marker = "-"
				}
				item := []string{m[4]}
				for i++; i < len(lines) && !blank(lines[i]) && indent(lines[i]) > len(m[1]) && !reBullet.MatchString(lines[i]); i++ {
					item = append(item, strings.TrimSpace(lines[i]))
				}
				i = c.paragraph(lines, i, prefix, m[1]+marker+" ", strings.Repeat(" ", len(m[1])+len(marker)+1), item, depth)
				inList = true
				continue
			}
			if indent(l) > 0 {
				body, next := block(lines, i)
				if inList { // un párrafo más del elemento de la lista
					c.blocks(body, prefix+"   ", depth+1)
				} else {
					c.blocks(body, prefix+"> ", depth+1)
				}
				i = next
				continue
			}
			inList = false
			if strings.HasPrefix(l, "| ") { // bloque de líneas: cada una en su renglón
				c.line(prefix, lineStart(c.inline(l[2:]))+"  ")
				i++
				continue
			}
			if m := reField.FindStringSubmatch(l); m != nil {
				c.line(prefix, "**"+escape(m[1])+":** "+c.inline(m[2])+"  ")
				i++
				continue
			}
			if i+1 < len(lines) && indent(lines[i+1]) > 0 && !blank(lines[i+1]) && !strings.HasSuffix(l, "::") { // lista de definiciones
				body, next := block(lines, i+1)
				c.line(prefix, "**"+c.inline(l)+"**")
				c.line(prefix, "")
				c.blocks(body, prefix+"> ", depth+1)
				i = next
				continue
			}
			par := []string{l}
			for i++; i < len(lines) && !blank(lines[i]) && indent(lines[i]) == 0; i++ {
				if i+1 < len(lines) && adornment(lines[i+1]) != 0 {
					break
				}
				par = append(par, strings.TrimRight(lines[i], " "))
			}
			i = c.paragraph(lines, i, prefix, "", "", par, depth)
		}
	}
}

// paragraph escribe un párrafo o un elemento de lista. Si termina en «::», el bloque sangrado que sigue es literal.
func (c *converter) paragraph(lines []string, next int, prefix, first, rest string, par []string, depth int) int {
	last := par[len(par)-1]
	literal := strings.HasSuffix(last, "::")
	if literal {
		switch {
		case last == "::":
			par = par[:len(par)-1]
		case strings.HasSuffix(last, " ::"):
			par[len(par)-1] = strings.TrimSuffix(last, " ::")
		default:
			par[len(par)-1] = strings.TrimSuffix(last, ":")
		}
	}
	if len(par) > 0 {
		for i, l := range strings.Split(c.inline(strings.Join(par, "\n")), "\n") {
			if i == 0 {
				c.line(prefix, first+lineStart(l))
			} else {
				c.line(prefix, rest+lineStart(l))
			}
		}
	}
	if !literal {
		return next
	}
	body, end := block(lines, next)
	if len(body) == 0 {
		return next
	}
	c.fenced(prefix+rest, "", body)
	return end
}

// lineStart evita que el principio de una línea de texto se lea como un título, una cita o una raya.
func lineStart(l string) string {
	if l != "" && strings.ContainsRune("#>=-+:", rune(l[0])) {
		return `\` + l
	}
	return l
}

func (c *converter) heading(prefix, style, title string) {
	level := 0
	for i, s := range c.heads {
		if s == style {
			level = i + 1
		}
	}
	if level == 0 {
		c.heads = append(c.heads, style)
		level = len(c.heads)
	}
	c.line(prefix, "")
	c.line(prefix, strings.Repeat("#", min(level, 6))+" "+c.inline(title))
	c.line(prefix, "")
}

func (c *converter) directive(lines []string, i int, prefix string, depth int) int {
	l := strings.TrimRight(lines[i], " ")
	body, next := block(lines, i+1)
	m := reDirective.FindStringSubmatch(l)
	if m == nil {
		return next // un comentario, un destino o una sustitución
	}
	name, arg := strings.ToLower(m[1]), strings.TrimSpace(m[2])
	options := map[string]string{}
	for len(body) > 0 {
		o := reOption.FindStringSubmatch(body[0])
		if o == nil {
			break
		}
		options[o[1]], body = o[2], body[1:]
	}
	for len(body) > 0 && body[0] == "" {
		body = body[1:]
	}
	switch name {
	case "code", "code-block", "sourcecode":
		c.fenced(prefix, arg, body)
	case "math":
		if arg != "" {
			body = append([]string{arg}, body...)
		}
		c.fenced(prefix, "math", body)
	case "image", "figure":
		if arg != "" && len(arg) <= maxURL {
			c.line(prefix, "")
			c.line(prefix, imageMarkdown(options["alt"], arg, options["target"]))
			c.line(prefix, "")
		}
		c.blocks(body, prefix, depth+1)
	case "contents":
		c.line(prefix, "")
		c.line(prefix, "[TOC]")
		c.line(prefix, "")
	case "raw", "include", "toctree", "highlight", "default-role", "role", "meta":
	default:
		if kind, ok := admonitions[name]; ok {
			c.line(prefix, "")
			c.line(prefix, "> [!"+kind+"]")
			if arg != "" {
				body = append([]string{arg}, body...)
			}
			c.blocks(body, prefix+"> ", depth+1)
			c.line(prefix, "")
			break
		}
		if arg != "" {
			c.line(prefix, "**"+c.inline(arg)+"**")
			c.line(prefix, "")
		}
		c.blocks(body, prefix, depth+1)
	}
	return next
}

var urlOut = strings.NewReplacer("<", "%3C", ">", "%3E", " ", "%20", "\n", "")

func linkMarkdown(text, url string) string {
	if url == "" || len(url) > maxURL {
		return escape(text)
	}
	return "[" + escape(text) + "](<" + urlOut.Replace(url) + ">)"
}

func imageMarkdown(alt, url, target string) string {
	out := "![" + escape(alt) + "](<" + urlOut.Replace(url) + ">)"
	if target != "" && len(target) <= maxURL {
		out = "[" + out + "](<" + urlOut.Replace(target) + ">)"
	}
	return out
}

// escape deja s como texto corriente en Markdown.
func escape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_[]<&~|$", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func code(s string) string {
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	if strings.HasPrefix(s, "`") || strings.HasSuffix(s, "`") {
		s = " " + s + " "
	}
	return fence + s + fence
}

// closing es dónde cierra mark en s, mirando como mucho maxSpan bytes; -1 si no.
func closing(s, mark string) int {
	return strings.Index(s[:min(len(s), maxSpan)], mark)
}

// spend dice si todavía se puede sustituir una referencia que añade n bytes.
func (c *converter) spend(n int) bool {
	if c.added+n > maxAdded {
		return false
	}
	c.added += n
	return true
}

func wordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// inline convierte el formato dentro de un párrafo.
func (c *converter) inline(s string) string {
	var b strings.Builder
	prevWord := false
	for i := 0; i < len(s); {
		rest := s[i:]
		switch {
		case strings.HasPrefix(rest, "``"):
			if n := closing(rest[2:], "``"); n > 0 {
				b.WriteString(code(rest[2 : 2+n]))
				i, prevWord = i+n+4, false
				continue
			}
			b.WriteString("\\`\\`")
			i, prevWord = i+2, false
			continue
		case rest[0] == ':' && reRole.MatchString(rest):
			open := strings.IndexByte(rest, '`') + 1
			if n := closing(rest[open:], "`"); n > 0 {
				text := rest[open : open+n]
				if a := strings.LastIndex(text, " <"); a > 0 && strings.HasSuffix(text, ">") {
					text = text[:a]
				}
				b.WriteString(code(strings.TrimPrefix(text, "~")))
				i, prevWord = i+open+n+1, false
				continue
			}
		case rest[0] == '`':
			if n := closing(rest[1:], "`"); n > 0 {
				text, end := rest[1:1+n], i+n+2
				ref := 0
				for ref < 2 && end+ref < len(s) && s[end+ref] == '_' {
					ref++
				}
				switch a := strings.LastIndexByte(text, '<'); {
				case ref > 0 && a >= 0 && strings.HasSuffix(text, ">"):
					label, url := strings.TrimSpace(text[:a]), strings.Join(strings.Fields(text[a+1:len(text)-1]), "")
					if label == "" {
						label = url
					}
					b.WriteString(linkMarkdown(label, url))
				case ref > 0:
					if url := c.links[key(text)]; url != "" && c.spend(len(url)) {
						b.WriteString(linkMarkdown(text, url))
					} else {
						b.WriteString(escape(text))
					}
				default:
					b.WriteString("*" + escape(text) + "*")
				}
				i, prevWord = end+ref, false
				continue
			}
		case strings.HasPrefix(rest, "**"):
			if n := closing(rest[2:], "**"); n > 0 && rest[2] != ' ' {
				b.WriteString("**" + escape(rest[2:2+n]) + "**")
				i, prevWord = i+n+4, false
				continue
			}
			b.WriteString(`\*\*`)
			i, prevWord = i+2, false
			continue
		case rest[0] == '*' && len(rest) > 1 && rest[1] != ' ' && !prevWord:
			if n := closing(rest[1:], "*"); n > 0 {
				b.WriteString("*" + escape(rest[1:1+n]) + "*")
				i, prevWord = i+n+2, false
				continue
			}
		case rest[0] == '|' && len(rest) > 1 && rest[1] != ' ':
			if n := closing(rest[1:], "|"); n > 0 {
				name, end := rest[1:1+n], i+n+2
				url := ""
				if end < len(s) && s[end] == '_' {
					url, end = c.links[key(name)], end+1
				}
				if img, ok := c.images[key(name)]; ok {
					if url != "" {
						img.target = url
					}
					if c.spend(len(img.url) + len(img.target)) {
						b.WriteString(imageMarkdown(name, img.url, img.target))
						i, prevWord = end, false
						continue
					}
				}
			}
		case !prevWord && (strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://")):
			n := strings.IndexAny(rest, " \n<>`")
			if n < 0 {
				n = len(rest)
			}
			b.WriteString(rest[:n])
			i, prevWord = i+n, false
			continue
		}
		r, n := utf8.DecodeRuneInString(rest)
		if !prevWord && wordRune(r) { // «palabra_» con un destino apuntado
			end := n
			for end < len(rest) && end < maxSpan {
				q, m := utf8.DecodeRuneInString(rest[end:])
				if !wordRune(q) && q != '-' && q != '.' {
					break
				}
				end += m
			}
			if end < len(rest) && rest[end] == '_' {
				if after, _ := utf8.DecodeRuneInString(rest[end+1:]); !wordRune(after) && after != '_' {
					if url := c.links[key(rest[:end])]; url != "" && c.spend(len(url)) {
						b.WriteString(linkMarkdown(rest[:end], url))
						i, prevWord = i+end+1, false
						continue
					}
				}
			}
		}
		b.WriteString(escape(rest[:n]))
		prevWord = wordRune(r)
		i += n
	}
	return b.String()
}
