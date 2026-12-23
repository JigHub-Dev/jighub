package avisoref

import (
	"net/url"
	"regexp"
	"strings"
)

// Mark es el parámetro que llevan los enlaces que salen en un aviso, al teléfono o por correo: sin sesión, la web manda con él a
// entrar en vez de decir que la página no está (internal/web/aviso_sin_sesion.go). Su valor es el ancla del enlace, que el
// navegador no manda al servidor y se perdería al entrar; «1» si no lleva ninguna.
const Mark = "de_aviso"

var anchor = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,99}$`)

// Marked es link con la marca puesta, antes de su ancla; la dirección vacía sigue vacía.
func Marked(link string) string {
	if link == "" {
		return ""
	}
	page, frag, hasFrag := strings.Cut(link, "#")
	sep := "?"
	if strings.Contains(page, "?") {
		sep = "&"
	}
	value := "1"
	if anchor.MatchString(frag) {
		value = frag
	}
	page += sep + Mark + "=" + value
	if hasFrag {
		page += "#" + frag
	}
	return page
}

// Unmarked es u sin la marca, con el resto de la consulta tal como venía; frag es el ancla que traía ("" si ninguna o si no
// tiene forma de ancla) y marked dice si la llevaba.
func Unmarked(u url.URL) (clean url.URL, frag string, marked bool) {
	var rest []string
	for _, part := range strings.Split(u.RawQuery, "&") {
		name, value, _ := strings.Cut(part, "=")
		if name != Mark {
			rest = append(rest, part)
			continue
		}
		marked = true
		if anchor.MatchString(value) {
			frag = value
		}
	}
	if marked {
		u.RawQuery = strings.Join(rest, "&")
	}
	return u, frag, marked
}
