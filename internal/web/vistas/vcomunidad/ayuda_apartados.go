package vcomunidad

import (
	"context"
	"regexp"
	"strings"

	"jighub/internal/textos"
)

// helpPart es el trozo de una página que va desde un encabezado hasta el siguiente. El primero, sin ancla ni nivel, es la
// entradilla: lo que hay antes del primer encabezado.
type HelpPart struct {
	Id, Title            string `json:"-"`
	Level                int    `json:"-"` // el del encabezado en el HTML: 2 a 6
	Plain                string `json:"-"`
	FoldTitle, FoldPlain string `json:"-"`
}

var (
	// reHelpHeading son los encabezados con ancla que pinta internal/md. Un «##» del archivo sale como h3.
	ReHelpHeading = regexp.MustCompile(`(?s)<h([2-6]) id="([^"]+)"[^>]*>(.*?)</h[2-6]>`)
	reHelpMDHead  = regexp.MustCompile(`^ {0,3}(#{1,6})[ \t]+\S`)
	reHelpFence   = regexp.MustCompile("^ {0,3}(`{3,}|~{3,})(.*)$")
)

// bestPart elige a qué apartado lleva un resultado: el que más trae de las palabras que el título de la página no explica. nil
// es la página desde arriba. rest son esas palabras.
func (p *HelpPage) bestPart(words []string) (best *HelpPart, rest []string) {
	for _, w := range words {
		if !strings.Contains(p.FoldTitle, w) {
			rest = append(rest, w)
		}
	}
	top := 0
	for i := range p.Parts {
		part, score := &p.Parts[i], 0
		for _, w := range rest {
			n, t := strings.Count(part.FoldPlain, w), strings.Contains(part.FoldTitle, w)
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
	if best == nil || best.Id == "" {
		return nil, rest
	}
	return best, rest
}

// section es un apartado en markdown, con sus subapartados, por su ancla.
func (p *HelpPage) Section(anchor string) (title, body string, ok bool) {
	if to, alias := p.Aliases[anchor]; alias {
		anchor = to
	}
	at := -1
	for i, part := range p.Parts {
		if part.Id != "" && part.Id == anchor {
			at = i
			break
		}
	}
	if at < 0 {
		return "", "", false
	}
	part := p.Parts[at]
	if md, found := helpMarkdownSection(p.Src, at-1, len(p.Parts)-1); found {
		return part.Title, md, true
	}
	return part.Title, "## " + part.Title + "\n\n" + part.Plain + "\n", true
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
func helpLead(part string) string {
	const n = 150
	text := []rune(part)
	if len(text) <= n {
		return part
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
func (h HelpHit) Where(ctx context.Context) string {
	if h.Section == "" {
		return helpGroupName(ctx, h.Page.Group)
	}
	return helpGroupName(ctx, h.Page.Group) + textos.ComunidadPortalAyudaApartado.T(ctx, h.Section)
}
