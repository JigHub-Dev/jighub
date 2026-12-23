package vbase

import (
	"net/url"
	"strings"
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

// loginHref es la dirección de «Entrar» que vuelve a back; sin una ruta válida, la de siempre.
func LoginHref(back string) string {
	if !SafeReturn(back) {
		return "/entrar"
	}
	return "/entrar?volver=" + url.QueryEscape(back)
}
