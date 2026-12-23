package marcado

import (
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	maxDrawer = 100 // líneas que puede ocupar un cajón :NOMBRE: … :END:
)

var (
	reOrgHead    = regexp.MustCompile(`^(\*{1,6}) +(.*)$`)
	reOrgBegin   = regexp.MustCompile(`(?i)^ *#\+begin_([a-z]{1,20})(?: +(\S{1,30}))?`)
	reOrgKeyword = regexp.MustCompile(`^ *#\+([A-Za-z_]{1,30}):\s*(.*)$`)
	reOrgList    = regexp.MustCompile(`^( *)([-+]|\d{1,9}[.)])( +)(.*)$`)
	reOrgDrawer  = regexp.MustCompile(`^ *:[A-Za-z_-]{1,30}: *$`)
	reOrgRule    = regexp.MustCompile(`^ *\|[-+]*\|? *$`)
)

var orgImages = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".webp": true}

// FromOrg es un documento de Org mode como Markdown: títulos, listas, bloques, tablas, enlaces y énfasis.
func FromOrg(src []byte) []byte {
	return convertir(src, fromOrgHere)
}

func fromOrgHere(src []byte) []byte {
	c := &converter{links: map[string]string{}, images: map[string]image{}}
	c.org(sourceLines(src), "", 0)
	return []byte(c.out.String())
}

// orgPlain es un párrafo como Markdown, sin que su primer signo abra un título, una cita o subraye la línea de arriba.
func (c *converter) orgPlain(s string) string {
	out := c.orgInline(s)
	if out != "" && strings.ContainsRune("#>=-+", rune(out[0])) {
		out = `\` + out
	}
	return out
}

func (c *converter) org(lines []string, prefix string, depth int) {
	inList := false
	for i := 0; i < len(lines); i++ {
		l := strings.TrimRight(lines[i], " ")
		trimmed := strings.TrimLeft(l, " ")
		if m := reOrgBegin.FindStringSubmatch(l); m != nil {
			kind := strings.ToLower(m[1])
			closeLine := "#+end_" + kind
			end := i + 1
			for end < len(lines) && !strings.EqualFold(strings.TrimSpace(lines[end]), closeLine) {
				end++
			}
			body := lines[i+1 : end] // sin cierre, el bloque es el resto
			i, inList = end, false
			switch {
			case kind == "comment" || kind == "export":
			case kind == "src":
				c.fenced(prefix, m[2], body)
			case (kind == "quote" || kind == "center" || kind == "verse") && depth < maxDepth:
				c.line(prefix, "")
				c.org(body, prefix+"> ", depth+1)
				c.line(prefix, "")
			default:
				c.fenced(prefix, "", body)
			}
			continue
		}
		if m := reOrgKeyword.FindStringSubmatch(l); m != nil {
			if strings.EqualFold(m[1], "title") && m[2] != "" {
				c.line(prefix, "# "+c.orgInline(m[2]))
				c.line(prefix, "")
			}
			continue // el resto son ajustes de Emacs
		}
		if trimmed == "#" || strings.HasPrefix(trimmed, "# ") {
			continue // comentario
		}
		if reOrgDrawer.MatchString(l) {
			end := i + 1
			for end < len(lines) && end-i <= maxDrawer && !strings.EqualFold(strings.TrimSpace(lines[end]), ":end:") {
				end++
			}
			if end < len(lines) && end-i <= maxDrawer {
				i = end
				continue
			}
		}
		if trimmed == ":" || strings.HasPrefix(trimmed, ": ") { // ancho fijo
			var body []string
			for ; i < len(lines); i++ {
				t := strings.TrimLeft(lines[i], " ")
				if t != ":" && !strings.HasPrefix(t, ": ") {
					break
				}
				body = append(body, strings.TrimPrefix(strings.TrimPrefix(t, ":"), " "))
			}
			i--
			c.fenced(prefix, "", body)
			inList = false
			continue
		}
		if strings.HasPrefix(trimmed, "|") {
			var rows []string
			for ; i < len(lines) && strings.HasPrefix(strings.TrimLeft(lines[i], " "), "|"); i++ {
				rows = append(rows, lines[i])
			}
			i--
			c.orgTable(prefix, rows)
			inList = false
			continue
		}
		if m := reOrgHead.FindStringSubmatch(l); m != nil {
			c.line(prefix, "")
			c.line(prefix, strings.Repeat("#", len(m[1]))+" "+c.orgInline(m[2]))
			c.line(prefix, "")
			inList = false
			continue
		}
		if m := reOrgList.FindStringSubmatch(l); m != nil && len(m[1]) <= 32 {
			marker := m[2]
			if marker == "+" {
				marker = "-"
			}
			text, box := m[4], ""
			for _, mark := range []string{"[ ] ", "[X] ", "[x] ", "[-] "} {
				if rest, ok := strings.CutPrefix(text, mark); ok {
					text, box = rest, "[ ] "
					if mark[1] == 'X' || mark[1] == 'x' {
						box = "[x] "
					}
					break
				}
			}
			if !inList {
				c.line(prefix, "")
			}
			c.line(prefix, m[1]+marker+" "+box+c.orgInline(text))
			inList = true
			continue
		}
		switch {
		case trimmed == "":
			c.line(prefix, "")
		case len(trimmed) >= 5 && strings.Trim(trimmed, "-") == "":
			c.line(prefix, "")
			c.line(prefix, "---")
			inList = false
		case inList && trimmed != l: // sigue el punto de arriba
			c.line(prefix, "   "+c.orgPlain(trimmed))
		default:
			inList = false
			c.line(prefix, c.orgPlain(trimmed))
		}
	}
}

// orgTable escribe las filas «| a | b |»; la primera hace de cabecera y las rayas «|---+---|» se saltan.
func (c *converter) orgTable(prefix string, rows []string) {
	width, cells := 0, 0
	c.line(prefix, "")
	for _, r := range rows {
		r = strings.TrimSpace(r)
		if reOrgRule.MatchString(r) {
			continue
		}
		parts := strings.SplitN(strings.TrimSuffix(strings.TrimPrefix(r, "|"), "|"), "|", maxColumns+1)
		parts = parts[:min(len(parts), maxColumns)]
		header := width == 0
		if header {
			width = len(parts)
		}
		if cells += width; cells > maxCells {
			break
		}
		out := "|"
		for j := range width {
			cell := ""
			if j < len(parts) {
				cell = c.orgInline(strings.TrimSpace(parts[j]))
			}
			out += " " + cell + " |"
		}
		c.line(prefix, out)
		if header {
			c.line(prefix, "|"+strings.Repeat("---|", width))
		}
	}
	c.line(prefix, "")
}

// orgLink es «[[destino]]» o «[[destino][texto]]».
func (c *converter) orgLink(target, label string) string {
	url := strings.TrimPrefix(target, "file:")
	if strings.HasPrefix(url, "*") || strings.HasPrefix(url, "#") || strings.HasPrefix(url, "id:") { // destinos dentro de Emacs
		if label == "" {
			label = strings.TrimLeft(url, "*#")
		}
		return escape(label)
	}
	if label == "" {
		if orgImages[strings.ToLower(path.Ext(url))] && len(url) <= maxURL {
			return imageMarkdown("", url, "")
		}
		label = url
	}
	return linkMarkdown(label, url)
}

// orgSpan busca el cierre de un énfasis que abre s[0]: pegado a texto por dentro y no seguido de letra o cifra.
func orgSpan(s string) int {
	if len(s) < 3 || s[1] == ' ' {
		return -1
	}
	limit := min(len(s), maxSpan)
	for j := 2; j < limit; j++ {
		if s[j] != s[0] || s[j-1] == ' ' {
			continue
		}
		if j+1 < len(s) {
			if next, _ := utf8.DecodeRuneInString(s[j+1:]); wordRune(next) {
				continue
			}
		}
		return j
	}
	return -1
}

func (c *converter) orgInline(s string) string {
	var b strings.Builder
	prevWord := false
	for i := 0; i < len(s); {
		rest := s[i:]
		if strings.HasPrefix(rest, "[[") {
			if n := closing(rest[2:], "]]"); n > 0 {
				target, label, _ := strings.Cut(rest[2:2+n], "][")
				b.WriteString(c.orgLink(target, label))
				i, prevWord = i+n+4, false
				continue
			}
		}
		if !prevWord && strings.ContainsRune("*/_=~+", rune(rest[0])) {
			if n := orgSpan(rest); n > 0 {
				inner := rest[1:n]
				switch rest[0] {
				case '=', '~':
					b.WriteString(code(inner))
				case '*':
					b.WriteString("**" + escape(inner) + "**")
				case '/':
					b.WriteString("*" + escape(inner) + "*")
				case '+':
					b.WriteString("~~" + escape(inner) + "~~")
				default:
					b.WriteString(escape(inner)) // subrayado: Markdown no lo tiene
				}
				i, prevWord = i+n+1, false
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(rest)
		if strings.HasPrefix(rest, "http://") || strings.HasPrefix(rest, "https://") { // las direcciones sueltas, enteras
			end := strings.IndexAny(rest, " <>")
			if end < 0 {
				end = len(rest)
			}
			b.WriteString(rest[:end])
			i, prevWord = i+end, true
			continue
		}
		b.WriteString(escape(string(r)))
		prevWord = wordRune(r)
		i += size
	}
	return b.String()
}
