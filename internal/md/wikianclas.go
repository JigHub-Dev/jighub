package md

// A qué secciones de una página de la wiki se puede llegar con «#»: para la revisión de enlaces rotos (internal/wiki).

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

// WikiAnchors son los id que tiene una página de la wiki pintada (encabezados y notas al pie; el HTML crudo no se pinta). ok
// false: la página no se pudo pintar con formato y no se sabe cuáles tiene.
func WikiAnchors(ctx context.Context, src string) (ids map[string]bool, ok bool) {
	if tooCostly([]byte(src)) {
		return nil, false
	}
	out, err := RenderRichWith([]byte(src), nil, RichOptions{Ctx: ctx, Wiki: &WikiLinks{Base: "/wiki"}})
	if err != nil && !errors.Is(err, ErrNoColor) || strings.HasPrefix(out, "<p>"+PlainNotice) || strings.HasPrefix(out, "<p>"+unformatted) {
		return nil, false
	}
	ids = map[string]bool{}
	z := html.NewTokenizer(strings.NewReader(out))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ids, true
		case html.StartTagToken, html.SelfClosingTagToken:
			for _, more := z.TagName(); more; {
				var k, v []byte
				k, v, more = z.TagAttr()
				if string(k) == "id" {
					ids[string(v)] = true
				}
			}
		}
	}
}

// AnchorReaches dice si «#fragment» lleva a alguno de los ids de WikiAnchors, como lo resuelven el navegador y
// web/src/js/ancla.js: tal cual o como el título del encabezado, sin mayúsculas ni tildes. Vacío es el principio de la página.
func AnchorReaches(fragment string, ids map[string]bool) bool {
	h, err := url.PathUnescape(fragment)
	if err != nil {
		h = fragment
	}
	h = strings.TrimPrefix(h, idPrefix)
	if h == "" || ids[idPrefix+h] {
		return true
	}
	folded, _, err := transform.String(transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn))), h)
	if err != nil {
		return false
	}
	p := strings.Join(strings.FieldsFunc(strings.ToLower(folded), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}), "-")
	return p != "" && ids[idPrefix+p]
}
