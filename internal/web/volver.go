package web

import (
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/store"
)

// Volver a la dirección que se pedía después de entrar. La usan la autorización de aplicaciones (/oauth/authorize) y el botón
// «Entrar» de la página 404, que no puede saber si lo pedido es privado o no existe (docs/COMUNIDAD-WEB.md, «Lo que no se ve»).
// Solo se recuerdan rutas de esta misma web: nada de redirección abierta.

const (
	returnCookie = "jighub_volver"
	maxReturn    = 3000
)

// safeReturn dice si v es una ruta de esta web: empieza por una sola «/», sin esquema ni servidor, sin barras invertidas ni
// caracteres de control (los navegadores quitan tabuladores y saltos, y «/\t/otro.sitio» acabaría fuera).
func safeReturn(v string) bool {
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
func loginHref(back string) string {
	if !safeReturn(back) {
		return "/entrar"
	}
	return "/entrar?volver=" + url.QueryEscape(back)
}

func (s *Server) setReturnCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: returnCookie, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
}

// rememberReturn guarda 15 minutos la dirección a la que volver después de entrar.
func (s *Server) rememberReturn(w http.ResponseWriter, to string) {
	if safeReturn(to) {
		s.setReturnCookie(w, base64.RawURLEncoding.EncodeToString([]byte(to)), 900)
	}
}

// takeReturn saca (una sola vez) la dirección recordada; "" si no hay o no es de fiar.
func (s *Server) takeReturn(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(returnCookie)
	if err != nil {
		return ""
	}
	s.setReturnCookie(w, "", -1)
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || !safeReturn(string(b)) {
		return ""
	}
	return string(b)
}

// newAccountDest es adónde va una cuenta recién creada: a sus primeros pasos, salvo que venía a abrir algo concreto
// (entonces a /proyectos, que la devuelve allí con resumeReturn).
func newAccountDest(r *http.Request) string {
	if _, err := r.Cookie(returnCookie); err == nil {
		return "/proyectos"
	}
	return "/bienvenida"
}

// resumeReturn lleva a la dirección recordada a quien acaba de entrar: toda entrada acaba en /proyectos.
func (s *Server) resumeReturn(next func(http.ResponseWriter, *http.Request, store.User)) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		if to := s.takeReturn(w, r); to != "" {
			// La entrada SSO sale del sitio y a esta página se puede haber llegado enviando un formulario (el código de dos pasos).
			if strings.HasPrefix(to, "/sso/") {
				s.leavePage(w, r, to, "Seguimos con lo que ibas a abrir")
				return
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		next(w, r, u)
	}
}
