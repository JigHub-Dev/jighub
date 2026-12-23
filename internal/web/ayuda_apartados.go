package web

// Los apartados de una página de ayuda: de ellos salen «En esta página», el apartado al que lleva un resultado de la búsqueda y
// la lectura de un solo apartado por la API, MCP y la terminal. Todo sale del HTML ya pintado, así que las anclas son las que
// tiene la página de verdad.

import (
	"html"
	"regexp"
	"strings"
)

// helpPart es el trozo de una página que va desde un encabezado hasta el siguiente. El primero, sin ancla ni nivel, es la
// entradilla: lo que hay antes del primer encabezado.
type helpPart struct {
	id, title            string
	level                int // el del encabezado en el HTML: 2 a 6
	plain                []rune
	foldTitle, foldPlain string
}

var (
	// reHelpHeading son los encabezados con ancla que pinta internal/md. Un «##» del archivo sale como h3.
	reHelpHeading = regexp.MustCompile(`(?s)<h([2-6]) id="([^"]+)"[^>]*>(.*?)</h[2-6]>`)
	reHelpMDHead  = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+\S`)
	reHelpFence   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
)

func helpPlain(fragment string) string {
	return strings.TrimSpace(reWS.ReplaceAllString(html.UnescapeString(reTag.ReplaceAllString(fragment, "")), " "))
}

func newHelpPart(id, title string, level int, fragment string) helpPart {
	text := helpPlain(fragment)
	return helpPart{id: id, title: title, level: level, plain: []rune(text), foldTitle: fold(title), foldPlain: fold(text)}
}

// splitHelpParts corta el HTML de una página por sus encabezados.
func splitHelpParts(page string) []helpPart {
	marks := reHelpHeading.FindAllStringSubmatchIndex(page, -1)
	end := len(page)
	if len(marks) > 0 {
		end = marks[0][0]
	}
	parts := []helpPart{newHelpPart("", "", 0, page[:end])}
	for i, m := range marks {
		end = len(page)
		if i+1 < len(marks) {
			end = marks[i+1][0]
		}
		parts = append(parts, newHelpPart(page[m[4]:m[5]], helpPlain(page[m[6]:m[7]]), int(page[m[2]]-'0'), page[m[1]:end]))
	}
	return parts
}

// helpHeadings son los apartados de «En esta página»: los encabezados del nivel más alto que use la página.
func helpHeadings(parts []helpPart) []HelpHeading {
	top := 7
	for _, p := range parts {
		if p.level > 0 {
			top = min(top, p.level)
		}
	}
	var out []HelpHeading
	for _, p := range parts {
		if p.level == top {
			out = append(out, HelpHeading{ID: p.id, Text: p.title})
		}
	}
	return out
}

// bestPart elige a qué apartado lleva un resultado: el que más trae de las palabras que el título de la página no explica. nil
// es la página desde arriba. rest son esas palabras.
func (p *HelpPage) bestPart(words []string) (best *helpPart, rest []string) {
	for _, w := range words {
		if !strings.Contains(p.foldTitle, w) {
			rest = append(rest, w)
		}
	}
	top := 0
	for i := range p.parts {
		part, score := &p.parts[i], 0
		for _, w := range rest {
			n, t := strings.Count(part.foldPlain, w), strings.Contains(part.foldTitle, w)
			if n > 0 || t {
				score += 1000 // cuántas palabras distintas pesa más que cuántas veces
			}
			if t {
				score += 100
			}
			score += min(n, 5)
		}
		if score > top { // a igualdad, el que va antes
			best, top = part, score
		}
	}
	if best == nil || best.id == "" {
		return nil, rest
	}
	return best, rest
}

// section es un apartado en markdown, con sus subapartados, por su ancla.
func (p *HelpPage) section(anchor string) (title, body string, ok bool) {
	at := -1
	for i, part := range p.parts {
		if part.id != "" && part.id == anchor {
			at = i
			break
		}
	}
	if at < 0 {
		return "", "", false
	}
	part := p.parts[at]
	if md, found := helpMarkdownSection(p.src, at-1, len(p.parts)-1); found {
		return part.title, md, true
	}
	return part.title, "## " + part.title + "\n\n" + string(part.plain) + "\n", true
}

// helpMarkdownSection saca del markdown el apartado del encabezado número nth (desde 0). Solo vale si el archivo tiene los
// mismos encabezados que el HTML (total); si no, no se adivina.
func helpMarkdownSection(src string, nth, total int) (string, bool) {
	lines := strings.Split(src, "\n")
	var at, levels []int
	fence := ""
	for i, line := range lines {
		if m := reHelpFence.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1]
			case m[1][0] == fence[0] && len(m[1]) >= len(fence) && strings.TrimSpace(m[2]) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if m := reHelpMDHead.FindStringSubmatch(line); m != nil {
			at, levels = append(at, i), append(levels, len(m[1]))
		}
	}
	if len(at) != total || nth < 0 || nth >= total {
		return "", false
	}
	end := len(lines)
	for j := nth + 1; j < total; j++ {
		if levels[j] <= levels[nth] {
			end = at[j]
			break
		}
	}
	return strings.TrimSpace(strings.Join(lines[at[nth]:end], "\n")) + "\n", true
}

// helpLead es el principio de un texto, para el fragmento de un apartado donde lo buscado está solo en el encabezado.
func helpLead(text []rune) string {
	const n = 150
	if len(text) <= n {
		return string(text)
	}
	return strings.TrimSpace(string(text[:n])) + "…"
}

// Href es la dirección a la que lleva un resultado: la página o su apartado.
func (h HelpHit) Href() string {
	if h.Anchor == "" {
		return "/ayuda/" + h.Page.Slug
	}
	return "/ayuda/" + h.Page.Slug + "#" + h.Anchor
}

// Where dice en qué grupo está un resultado y, si lleva a un apartado, a cuál.
func (h HelpHit) Where() string {
	if h.Section == "" {
		return h.Page.Group
	}
	return h.Page.Group + " · apartado «" + h.Section + "»"
}
