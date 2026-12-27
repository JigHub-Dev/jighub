package web

import (
	"context"
	"html"
	"net/url"
	"regexp"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// maxMissingChecks acota las preguntas a jig por una vista previa: un README con cientos de imágenes no las comprueba todas.
const maxMissingChecks = 30

var reMediaTag = regexp.MustCompile(`<(img|source)\b[^>]*>`)
var reMediaURL = regexp.MustCompile(`\s(src|srcset)="([^"]*)"`)
var reAlt = regexp.MustCompile(`\salt="([^"]*)"`)

// markMissingImages cambia, en una vista previa, las imágenes del proyecto que todavía no existen en el @N por un aviso que lo
// dice (en lugar de una imagen rota). Las externas van por el proxy y no se comprueban aquí.
func (s *Server) markMissingImages(ctx context.Context, p store.Project, tx uint64, rawBase, doc string) string {
	seen := map[string]bool{}
	checks := 0
	missing := func(u string) (string, bool) {
		rel, ok := strings.CutPrefix(u, rawBase+"/")
		if !ok {
			return "", false
		}
		rel, err := url.PathUnescape(rel)
		if err != nil {
			return "", false
		}
		if v, done := seen[rel]; done {
			return rel, v
		}
		if checks >= maxMissingChecks {
			return rel, false
		}
		checks++
		_, err = s.jd.Cat(ctx, p.JigdProject, tx, rel)
		seen[rel] = jigd.IsNotFound(err)
		return rel, seen[rel]
	}
	return reMediaTag.ReplaceAllStringFunc(doc, func(tag string) string {
		m := reMediaURL.FindStringSubmatch(tag)
		if m == nil {
			return tag
		}
		first, _, _ := strings.Cut(html.UnescapeString(m[2]), " ")
		rel, gone := missing(strings.TrimSuffix(first, ","))
		if !gone {
			return tag
		}
		if strings.HasPrefix(tag, "<source") {
			return "" // sin esta fuente, el navegador usa la imagen de reserva
		}
		alt := ""
		if a := reAlt.FindStringSubmatch(tag); a != nil && a[1] != "" {
			alt = " (" + a[1] + ")" // ya viene escapado
		}
		return `<span class="img-ausente" role="note">` + textos.ProyectoVariosImagenAusente.T(ctx, html.EscapeString(rel)) + alt +
			textos.ProyectoVariosAunNoEnTronco.T(ctx) + `</span>`
	})
}
