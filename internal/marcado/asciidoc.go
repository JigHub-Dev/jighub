package marcado

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxAttrs     = 200
	maxAttrValue = 500
	maxColumns   = 20
	maxCells     = 2000
)

var (
	reAttr       = regexp.MustCompile(`^:(!?[A-Za-z0-9_][A-Za-z0-9_-]{0,60}!?):(?:\s+(.*))?$`)
	reAdocHead   = regexp.MustCompile(`^(={1,6})\s+(.*)$`)
	reAdocList   = regexp.MustCompile(`^\s*(\*{1,5}|-|\.{1,5}|\d{1,9}\.)\s+(.*)$`)
	reAdmonition = regexp.MustCompile(`^(NOTE|TIP|IMPORTANT|WARNING|CAUTION):\s+(.*)$`)
	reImageBlock = regexp.MustCompile(`^image::([^\s\[]+)\[(.*)\]$`)
	reTerm       = regexp.MustCompile(`^([^\s].{0,200}?)::(?:\s+(.*))?$`)
	reAttrRef    = regexp.MustCompile(`^\{([A-Za-z0-9_][A-Za-z0-9_-]{0,60})\}`)
	reMacroURL   = regexp.MustCompile(`^(?:https?://|mailto:|link:|xref:)([^\s\[\]<>]*)\[`)
)

// FromAsciiDoc es un AsciiDoc como Markdown.
func FromAsciiDoc(src []byte) []byte {
	return convertir(src, fromAsciiDocHere)
}

func fromAsciiDocHere(src []byte) []byte {
	c := &converter{links: map[string]string{}, images: map[string]image{}}
	c.adoc(sourceLines(src), "", 0)
	return []byte(c.out.String())
}

// delimiter es la raya que abre un bloque delimitado, o "".
func delimiter(l string) string {
	if l == "--" || l == "|===" {
		return l
	}
	if len(l) >= 4 && strings.ContainsRune("-.=_*+/", rune(l[0])) && strings.Trim(l, l[:1]) == "" {
		return l
	}
	return ""
}

func (c *converter) attribute(name, value string) {
	name = strings.ToLower(name)
	if strings.HasPrefix(name, "!") || strings.HasSuffix(name, "!") {
		delete(c.links, strings.Trim(name, "!"))
		return
	}
	if len(c.links) < maxAttrs && len(value) <= maxAttrValue {
		c.links[name] = value
	}
}

// adoc convierte lines. Los atributos del documento (`:nombre: valor`) se guardan en c.links según aparecen.
func (c *converter) adoc(lines []string, prefix string, depth int) {
	if depth > maxDepth {
		c.fenced(prefix, "", lines)
		return
	}
	lang, admonition, source, toc := "", "", false, false
	for i := 0; i < len(lines); {
		l := strings.TrimRight(lines[i], " ")
		if d := delimiter(l); d != "" {
			end := i + 1
			for end < len(lines) && strings.TrimRight(lines[end], " ") != d {
				end++
			}
			body := lines[i+1 : end]
			switch {
			case d == "|===":
				c.table(prefix, body)
			case d[0] == '/' || d[0] == '+':
				// comentario o HTML tal cual: no sale
			case d[0] == '.' || d[0] == '-' && d != "--":
				c.fenced(prefix, lang, body)
			default:
				inner := prefix
				if admonition != "" {
					c.line(prefix, "")
					c.line(prefix, "> [!"+admonition+"]")
					inner += "> "
				} else if d[0] == '_' || d[0] == '*' {
					c.line(prefix, "")
					inner += "> "
				}
				c.adoc(body, inner, depth+1)
				c.line(prefix, "")
			}
			lang, admonition, source = "", "", false
			i = end + 1
			continue
		}
		switch {
		case l == "" || l == "+":
			c.line(prefix, "")
			i++
		case strings.HasPrefix(l, "```"):
			end := i + 1
			for end < len(lines) && strings.TrimSpace(lines[end]) != "```" {
				end++
			}
			c.fenced(prefix, strings.TrimSpace(l[3:]), lines[i+1:end])
			i = end + 1
		case source: // [source] sin raya: hasta el siguiente blanco
			end := i
			for end < len(lines) && !blank(lines[end]) {
				end++
			}
			c.fenced(prefix, lang, lines[i:end])
			lang, source = "", false
			i = end
		case strings.HasPrefix(l, "//"):
			i++
		case reAttr.MatchString(l):
			m := reAttr.FindStringSubmatch(l)
			c.attribute(m[1], strings.TrimSpace(m[2]))
			toc = toc || strings.EqualFold(m[1], "toc")
			i++
		case strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") && !strings.HasPrefix(l, "[ ]") && !strings.HasPrefix(l, "[x]"):
			attrs := strings.Split(strings.Trim(l, "[]"), ",")
			switch first := strings.TrimSpace(attrs[0]); first {
			case "source":
				source = true
				if len(attrs) > 1 {
					lang = strings.TrimSpace(attrs[1])
				}
			case "NOTE", "TIP", "IMPORTANT", "WARNING", "CAUTION":
				admonition = first
			}
			i++
		case reAdocHead.MatchString(l):
			m := reAdocHead.FindStringSubmatch(l)
			c.line(prefix, "")
			c.line(prefix, strings.Repeat("#", len(m[1]))+" "+c.adocInline(m[2]))
			c.line(prefix, "")
			i++
		case l == "'''":
			c.line(prefix, "")
			c.line(prefix, "---")
			i++
		case l == "toc::[]":
			c.line(prefix, "")
			c.line(prefix, "[TOC]")
			c.line(prefix, "")
			toc = false
			i++
		case strings.HasPrefix(l, "include::") || strings.HasPrefix(l, "ifdef::") || strings.HasPrefix(l, "ifndef::") || strings.HasPrefix(l, "endif::"):
			i++
		case reImageBlock.MatchString(l):
			m := reImageBlock.FindStringSubmatch(l)
			c.line(prefix, "")
			c.line(prefix, c.adocImage(m[1], m[2]))
			c.line(prefix, "")
			i++
		case len(l) > 1 && l[0] == '.' && l[1] != '.' && l[1] != ' ':
			c.line(prefix, "")
			c.line(prefix, "**"+c.adocInline(l[1:])+"**")
			c.line(prefix, "")
			i++
		case reAdocList.MatchString(l):
			m := reAdocList.FindStringSubmatch(l)
			level, marker := 1, "-"
			if m[1][0] == '*' || m[1][0] == '.' {
				level = len(m[1])
			}
			if m[1][0] != '*' && m[1][0] != '-' {
				marker = "1."
			}
			text, box := m[2], ""
			for _, b := range []string{"[ ] ", "[x] ", "[*] "} {
				if rest, ok := strings.CutPrefix(text, b); ok {
					text, box = rest, strings.Replace(b, "*", "x", 1)
				}
			}
			par, next := adocParagraph(lines, i+1, text)
			c.line(prefix, strings.Repeat("   ", level-1)+marker+" "+box+strings.ReplaceAll(c.adocInline(par), "\n", " "))
			i = next
		case reAdmonition.MatchString(l):
			m := reAdmonition.FindStringSubmatch(l)
			par, next := adocParagraph(lines, i+1, m[2])
			c.line(prefix, "")
			c.line(prefix, "> [!"+m[1]+"]")
			for _, t := range strings.Split(c.adocInline(par), "\n") {
				c.line(prefix, "> "+lineStart(t))
			}
			c.line(prefix, "")
			i = next
		case reTerm.MatchString(l):
			m := reTerm.FindStringSubmatch(l)
			c.line(prefix, "")
			c.line(prefix, "**"+c.adocInline(m[1])+"** "+c.adocInline(m[2]))
			i++
		case l[0] == ' ': // párrafo literal
			end := i
			for end < len(lines) && !blank(lines[end]) {
				end++
			}
			c.fenced(prefix, "", lines[i:end])
			i = end
		default:
			par, next := adocParagraph(lines, i+1, l)
			if admonition != "" {
				c.line(prefix, "> [!"+admonition+"]")
				for _, t := range strings.Split(c.adocInline(par), "\n") {
					c.line(prefix, "> "+lineStart(t))
				}
				admonition = ""
			} else {
				for _, t := range strings.Split(c.adocInline(par), "\n") {
					if body, ok := strings.CutSuffix(t, " +"); ok { // salto de renglón escrito
						t = body + "  "
					}
					c.line(prefix, lineStart(t))
				}
			}
			i = next
		}
		if toc && depth == 0 && i < len(lines) && blank(lines[i]) { // `:toc:` en la cabecera: el índice va tras ella
			c.line(prefix, "")
			c.line(prefix, "[TOC]")
			toc = false
		}
	}
}

// adocParagraph junta first con las líneas que siguen hasta un blanco o el principio de otro bloque.
func adocParagraph(lines []string, from int, first string) (string, int) {
	par := []string{first}
	i := from
	for ; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], " ")
		if l == "" || l == "+" || delimiter(l) != "" || reAdocList.MatchString(l) || reAdocHead.MatchString(l) ||
			strings.HasPrefix(l, "```") || strings.HasPrefix(l, "[") && strings.HasSuffix(l, "]") || reImageBlock.MatchString(l) {
			break
		}
		par = append(par, strings.TrimSpace(l))
	}
	return strings.Join(par, "\n"), i
}

// table es una tabla `|===`: la primera línea con celdas dice cuántas columnas hay. Si no se entiende, sale como texto.
func (c *converter) table(prefix string, body []string) {
	columns, cells := 0, []string{}
	for _, l := range body {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if !strings.HasPrefix(l, "|") {
			// Cada renglón copia la celda entera: sin tope, una de cien mil renglones cuesta el cuadrado de su tamaño.
			if len(cells) == 0 || len(cells[len(cells)-1])+len(l) > maxCell {
				columns = -1
				break
			}
			cells[len(cells)-1] += " " + l
			continue
		}
		parts := strings.Split(l[1:], "|")
		if columns == 0 {
			columns = len(parts)
		}
		for _, p := range parts {
			cells = append(cells, strings.TrimSpace(p))
		}
		if len(cells) > maxCells {
			break
		}
	}
	if columns < 1 || columns > maxColumns || len(cells) < columns || len(cells) > maxCells {
		c.fenced(prefix, "", body)
		return
	}
	row := func(r []string) {
		var b strings.Builder
		b.WriteByte('|')
		for k := range columns {
			cell := ""
			if k < len(r) {
				cell = c.adocInline(r[k])
			}
			b.WriteString(" " + cell + " |")
		}
		c.line(prefix, b.String())
	}
	c.line(prefix, "")
	row(cells[:columns])
	c.line(prefix, "|"+strings.Repeat(" --- |", columns))
	for k := columns; k < len(cells); k += columns {
		row(cells[k:min(k+columns, len(cells))])
	}
	c.line(prefix, "")
}

// adocImage es `image:ruta[texto,ancho,alto,link=destino]`.
func (c *converter) adocImage(url, attrs string) string {
	alt, _, _ := strings.Cut(attrs, ",")
	target := ""
	if _, after, ok := strings.Cut(attrs, "link="); ok {
		target, _, _ = strings.Cut(after, ",")
		target = strings.Trim(strings.TrimSpace(target), `"`)
	}
	if strings.HasPrefix(alt, "link=") {
		alt = ""
	}
	url = c.expand(url)
	if dir := c.links["imagesdir"]; dir != "" && !strings.Contains(url, "://") && !strings.HasPrefix(url, "/") {
		url = strings.TrimSuffix(dir, "/") + "/" + url
	}
	if len(url) > maxURL || !c.spend(len(c.links["imagesdir"])) {
		return escape(alt)
	}
	return imageMarkdown(strings.Trim(alt, `"`), url, c.expand(target))
}

// expand cambia cada {atributo} conocido por su valor, con el tope de lo sustituido.
func (c *converter) expand(s string) string {
	if !strings.Contains(s, "{") {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '{' {
			if m := reAttrRef.FindStringSubmatch(s[i:min(len(s), i+70)]); m != nil {
				if v, ok := c.links[strings.ToLower(m[1])]; ok && c.spend(len(v)) {
					b.WriteString(v)
					i += len(m[0])
					continue
				}
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// pair es un formato «constreñido»: la marca pegada al texto y sin letra por fuera. Devuelve lo de dentro y cuánto ocupa.
func pair(rest, mark string, prevWord bool) (string, int) {
	double := mark + mark
	if strings.HasPrefix(rest, double) { // **no constreñido**
		if n := closing(rest[2:], double); n > 0 {
			return rest[2 : 2+n], n + 4
		}
		return "", 0
	}
	if prevWord || len(rest) < 3 || rest[1] == ' ' {
		return "", 0
	}
	for from := 2; from < min(len(rest), maxSpan); {
		n := strings.Index(rest[from:min(len(rest), maxSpan)], mark)
		if n < 0 {
			break
		}
		end := from + n
		after, _ := utf8.DecodeRuneInString(rest[end+1:])
		if rest[end-1] != ' ' && !wordRune(after) {
			return rest[1:end], end + 1
		}
		from = end + 1
	}
	return "", 0
}

// adocInline convierte el formato dentro de un párrafo.
func (c *converter) adocInline(s string) string {
	s = c.expand(s)
	var b strings.Builder
	prevWord := false
	for i := 0; i < len(s); {
		rest := s[i:]
		switch {
		case strings.HasPrefix(rest, "+++"):
			if n := closing(rest[3:], "+++"); n >= 0 {
				b.WriteString(escape(rest[3 : 3+n]))
				i, prevWord = i+n+6, false
				continue
			}
		case rest[0] == '`':
			if text, n := pair(rest, "`", false); n > 0 {
				b.WriteString(code(strings.TrimSuffix(strings.TrimPrefix(text, "+"), "+")))
				i, prevWord = i+n, false
				continue
			}
		case rest[0] == '*' || rest[0] == '_':
			if text, n := pair(rest, rest[:1], prevWord); n > 0 {
				mark := "*"
				if rest[0] == '*' {
					mark = "**"
				}
				b.WriteString(mark + escape(text) + mark)
				i, prevWord = i+n, false
				continue
			}
		case strings.HasPrefix(rest, "<<"):
			if n := closing(rest[2:], ">>"); n > 0 {
				anchor, text, ok := strings.Cut(rest[2:2+n], ",")
				if !ok {
					b.WriteString(escape(anchor))
				} else {
					b.WriteString(linkMarkdown(strings.TrimSpace(text), "#"+strings.Trim(anchor, "_")))
				}
				i, prevWord = i+n+4, false
				continue
			}
		case strings.HasPrefix(rest, "image:"):
			if open := closing(rest, "["); open > 6 && !strings.ContainsAny(rest[6:open], " \n") {
				if n := closing(rest[open:], "]"); n > 0 {
					b.WriteString(c.adocImage(rest[6:open], rest[open+1:open+n]))
					i, prevWord = i+open+n+1, false
					continue
				}
			}
		case !prevWord && (strings.HasPrefix(rest, "http") || strings.HasPrefix(rest, "link:") || strings.HasPrefix(rest, "xref:") || strings.HasPrefix(rest, "mailto:")):
			if m := reMacroURL.FindStringSubmatch(rest[:min(len(rest), maxURL)]); m != nil {
				if n := closing(rest[len(m[0]):], "]"); n >= 0 {
					url := strings.TrimSuffix(m[0], "[")
					url = strings.TrimPrefix(strings.TrimPrefix(url, "link:"), "xref:")
					text := strings.TrimSuffix(rest[len(m[0]):len(m[0])+n], "^")
					if text == "" {
						text = url
					}
					b.WriteString(linkMarkdown(text, url))
					i, prevWord = i+len(m[0])+n+1, false
					continue
				}
			}
			if strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://") {
				n := strings.IndexAny(rest, " \n<>`[")
				if n < 0 {
					n = len(rest)
				}
				b.WriteString(rest[:n])
				i, prevWord = i+n, false
				continue
			}
		}
		if body, ok := strings.CutPrefix(rest, " +\n"); ok { // salto de renglón escrito, en medio del párrafo
			b.WriteString("  \n")
			i, prevWord = len(s)-len(body), false
			continue
		}
		r, n := utf8.DecodeRuneInString(rest)
		b.WriteString(escape(rest[:n]))
		prevWord = wordRune(r)
		i += n
	}
	return b.String()
}
