package vbase

import (
	"context"
	"net/url"
	"strings"

	"github.com/a-h/templ"

	"jighub/internal/obs"
	"jighub/internal/secretos"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

const (
	ReturnCookie = "jighub_volver"
	maxReturn    = 3000
)

// safeReturn dice si v es una ruta de esta web: empieza por una sola «/», sin esquema ni servidor, sin barras invertidas ni
// caracteres de control (los navegadores quitan tabuladores y saltos, y «/\t/otro.sitio» acabaría fuera).
func SafeReturn(v string) bool {
	if len(v) > maxReturn || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsRune(v, '\\') {
		return false
	}
	if strings.IndexFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return false
	}
	u, err := url.Parse(v)
	return err == nil && u.Scheme == "" && u.Host == "" && u.Opaque == ""
}

// PersonalLink dice si la dirección es un enlace para una sola persona (una invitación, uno llegado por correo): esa no se
// repite en la página.
func PersonalLink(v string) bool {
	_, query, _ := strings.Cut(v, "?")
	query = "?" + query // los nombres, los mismos que se tapan en el registro
	return strings.HasPrefix(v, "/invitacion/") || secretos.TaparPropios(v) != v || obs.Redact(query) != query
}

// loginHref es la dirección de «Entrar» que vuelve a back; sin una ruta válida, o en un PersonalLink, la de siempre.
func LoginHref(back string) string {
	if !SafeReturn(back) || PersonalLink(back) {
		return "/entrar"
	}
	return "/entrar?volver=" + url.QueryEscape(back)
}

// SignInAction es el «Entrar» de una página que sin cuenta solo dice que hace falta; con cuenta, nada.
func SignInAction(ctx context.Context, p Page) templ.Component {
	if p.User != nil {
		return nil
	}
	return ui.LinkButton(ui.ButtonProps{Variant: "secundario", Label: textos.ComunEntrar.T(ctx), Href: "/entrar", Icon: "log-in"})
}
