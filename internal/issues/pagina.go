package issues

import (
	"bytes"
	"context"
	"errors"
	"html"
	"regexp"
	"strings"

	"jighub/internal/md"
)

// bareURL es una dirección escrita tal cual, que la web enseña entera; con «](» delante es el destino de un enlace, que no.
var bareURL = regexp.MustCompile("(?i)(?:\\]\\()?(?:https?://|www\\.)[^\\s<>()\\[\\]\"'`]+")

const maxURLs, maxComments = 200, 100

// HiddenInPage dice si en raw hay algo que page, su HTML ya pintado, no enseña: la cuenta de VisibleText para quien ya tiene la
// página, salvo que una dirección a la vista no cuenta (aunque VisibleText no la copie). Con page «» (no se pudo pintar) avisa.
func HiddenInPage(raw, page string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	if _, cut := md.Painted(page); cut { // un tramo que no se pintó puede llevar cualquier cosa
		return true
	}
	written := unescapePercent(raw)
	// Cada dirección y cada comentario se buscan en la página entera: con demasiados no se compara, se avisa.
	if len(bareURL.FindAllStringIndex(written, maxURLs+1)) > maxURLs || len(htmlComment.FindAllStringIndex(raw, maxComments+1)) > maxComments {
		return true
	}
	// Un enlace sin nada que ver (sin texto ni imagen) no se enseña.
	text, drawn := shownText(page, func(b *bytes.Buffer, start int, _ string) bool { return len(bytes.TrimSpace(b.Bytes()[start:])) == 0 })
	seen, _ := copyableText(text)
	_, flat := md.Flatten(seen)
	read := unescapePercent(text)
	_, hidden := copyableText(raw)
	if _, entity := copyableText(html.UnescapeString(raw)); entity {
		hidden = true
	}
	unread := unreadURL(written, page, strings.ToLower(read)) // también las de una referencia sin usar, que lost perdona
	written = bareURL.ReplaceAllStringFunc(written, func(m string) string {
		// Solo se perdona la que se lee en la página: la de un comentario HTML o la de una definición suelta no.
		if strings.HasPrefix(m, "](") || !strings.Contains(read, m) && !strings.Contains(page, m) {
			return m
		}
		return " "
	})
	return hidden || drawn || flat || unread || unreadComment(raw, read) || oddTarget(raw) || lost(written, linkNote.ReplaceAllString(seen, " "))
}

// HiddenInMarkdown es HiddenInPage para quien solo tiene el markdown: lo pinta como un comentario. Sin poder pintarlo, avisa.
func HiddenInMarkdown(ctx context.Context, raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return false
	}
	page, err := md.RenderRichWith([]byte(raw), nil, md.RichOptions{Ctx: ctx})
	if err != nil && !errors.Is(err, md.ErrNoColor) {
		page = ""
	}
	return HiddenInPage(raw, page)
}

// unreadComment dice si raw trae un comentario HTML con palabras que la página no enseña (dentro de código sí se ven).
func unreadComment(raw, read string) bool {
	for _, c := range htmlComment.FindAllString(raw, -1) {
		inner := strings.TrimSuffix(strings.TrimPrefix(c, "<!--"), "-->")
		if word.MatchString(inner) && !strings.Contains(read, strings.TrimSpace(inner)) {
			return true
		}
	}
	return false
}

// oddTarget dice si el destino de un enlace no parece una dirección ni una ruta: una palabra suelta o una frase con %20.
func oddTarget(raw string) bool {
	for _, m := range linkTarget.FindAllString(raw, -1) {
		d := unescapePercent(strings.ReplaceAll(m[2:len(m)-1], "%20", " "))
		if d != "" && (strings.Contains(d, " ") || !strings.ContainsAny(d, "/.#:?")) {
			return true
		}
	}
	return false
}

// layoutTag es el HTML con el que se maqueta un README: etiquetas cuyos atributos no pueden llevar una frase.
var layoutTag = regexp.MustCompile(`(?i)</?(?:p|div|span|center|h[1-6]|a|img|picture|source|br|hr|b|i|em|strong|sub|sup|kbd|table|thead|tbody|tr|td|th|ul|ol|li|details|summary)` +
	`(?:\s+(?:(?:align|valign|width|height)="(?:left|right|center|middle|top|bottom|\d{1,4}%?)"|(?:src|srcset|href)="[^"<>\s]*"))*\s*/?>`)

// linkTarget es el destino de un enlace markdown sin título: una dirección, que la web enseña al pasar por encima.
var linkTarget = regexp.MustCompile(`\]\([^()\s<>"']*\)`)

// HiddenInDocument es HiddenInPage para un README o unas notas de versión: su maquetación y los destinos de sus enlaces (que la
// página reescribe hacia el proyecto) no cuentan como escondidos.
func HiddenInDocument(raw, page string) bool {
	if _, hidden := copyableText(raw); hidden {
		return true
	}
	return HiddenInPage(linkTarget.ReplaceAllString(layoutTag.ReplaceAllString(raw, " "), "] "), page)
}
