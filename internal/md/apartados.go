package md

// «En esta página»: los apartados de una página larga, sacados de lo ya pintado. Lo usan la wiki en la web y su API.

import (
	"html"
	"regexp"
	"strings"
)

// PageSection es un apartado: ID es su ancla en la página.
type PageSection struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Sub  bool   `json:"sub,omitempty"` // va debajo de otro apartado
}

var (
	// Los encabezados de una página pintada: `#`, `##` y `###` salen como h2, h3 y h4, con su id.
	sectionHeadings = regexp.MustCompile(`(?s)<h([2-4])\b[^>]*\sid="([^"]+)"[^>]*>(.*?)</h[2-4]>`)
	sectionTags     = regexp.MustCompile(`<[^>]+>`)
)

// PageSections da los apartados de una página pintada con tres o más; con menos estorban.
func PageSections(doc string) []PageSection {
	found := sectionHeadings.FindAllStringSubmatch(doc, -1)
	if len(found) < 3 {
		return nil
	}
	top := found[0][1]
	for _, m := range found {
		top = min(top, m[1])
	}
	out := make([]PageSection, 0, len(found))
	for _, m := range found {
		text := strings.TrimSpace(html.UnescapeString(sectionTags.ReplaceAllString(m[3], "")))
		if text != "" {
			out = append(out, PageSection{ID: m[2], Text: text, Sub: m[1] > top})
		}
	}
	return out
}
