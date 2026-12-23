package web

import (
	"html"
	"jighub/internal/web/vistas/vbase"
	"regexp"
	"strings"
)

// El índice de un markdown visto como documento: sus encabezados, con sangría según su nivel.

var reAnyHeading = regexp.MustCompile(`(?s)<h([2-6])\b[^>]*\sid="([^"]+)"[^>]*>(.*?)</h[2-6]>`)

const (
	maxOutline      = 200 // encabezados que se listan
	maxOutlineDepth = 3   // sangrías distintas
)

// fileOutline saca el índice del HTML ya pintado. Con menos de dos encabezados no hace falta.
func fileOutline(doc string) []vbase.HomeHeading {
	found := reAnyHeading.FindAllStringSubmatch(doc, maxOutline)
	if len(found) < 2 {
		return nil
	}
	top := 6
	out := make([]vbase.HomeHeading, 0, len(found))
	for _, m := range found {
		level := int(m[1][0] - '0')
		text := strings.TrimSpace(html.UnescapeString(reTag.ReplaceAllString(m[3], "")))
		if text == "" {
			continue
		}
		top = min(top, level)
		out = append(out, vbase.HomeHeading{ID: m[2], Text: text, Level: level})
	}
	for i := range out {
		out[i].Level = min(out[i].Level-top, maxOutlineDepth-1)
	}
	return out
}
