package web

// Los apartados de una página de ayuda: de ellos salen «En esta página», el apartado al que lleva un resultado de la búsqueda y
// la lectura de un solo apartado por la API, MCP y la terminal. Todo sale del HTML ya pintado, así que las anclas son las que
// tiene la página de verdad.

import (
	"html"
	"jighub/internal/web/vistas/vcomunidad"
	"strings"
)

func helpPlain(fragment string) string {
	return strings.TrimSpace(reWS.ReplaceAllString(html.UnescapeString(reTag.ReplaceAllString(fragment, "")), " "))
}

func newHelpPart(id, title string, level int, fragment string) vcomunidad.HelpPart {
	text := helpPlain(fragment)
	// La copia del ancla suelta el HTML del que sale.
	return vcomunidad.HelpPart{Id: strings.Clone(id), Title: title, Level: level, Plain: text, FoldTitle: vcomunidad.Fold(title), FoldPlain: vcomunidad.Fold(text)}
}

// splitHelpParts corta el HTML de una página por sus encabezados.
func splitHelpParts(page string) []vcomunidad.HelpPart {
	marks := vcomunidad.ReHelpHeading.FindAllStringSubmatchIndex(page, -1)
	end := len(page)
	if len(marks) > 0 {
		end = marks[0][0]
	}
	parts := []vcomunidad.HelpPart{newHelpPart("", "", 0, page[:end])}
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
func helpHeadings(parts []vcomunidad.HelpPart) []vcomunidad.HelpHeading {
	top := 7
	for _, p := range parts {
		if p.Level > 0 {
			top = min(top, p.Level)
		}
	}
	var out []vcomunidad.HelpHeading
	for _, p := range parts {
		if p.Level == top {
			out = append(out, vcomunidad.HelpHeading{ID: p.Id, Text: p.Title})
		}
	}
	return out
}
