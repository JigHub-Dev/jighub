package web

import (
	"encoding/base64"
	"net/http"
	"strings"

	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// Volver a la dirección que se pedía después de entrar. La usan la autorización de aplicaciones (/oauth/authorize) y el botón
// «Entrar» de la página 404, que no puede saber si lo pedido es privado o no existe (docs/COMUNIDAD-WEB.md, «Lo que no se ve»).
// Solo se recuerdan rutas de esta misma web: nada de redirección abierta.

func (s *Server) setReturnCookie(w http.ResponseWriter, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: vbase.ReturnCookie, Value: value, Path: "/", MaxAge: maxAge, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
}

// rememberReturn guarda 15 minutos la dirección a la que volver después de entrar.
func (s *Server) rememberReturn(w http.ResponseWriter, to string) {
	if vbase.SafeReturn(to) {
		s.setReturnCookie(w, base64.RawURLEncoding.EncodeToString([]byte(to)), 900)
	}
}

// takeReturn saca (una sola vez) la dirección recordada; "" si no hay o no es de fiar.
func (s *Server) takeReturn(w http.ResponseWriter, r *http.Request) string {
	c, err := r.Cookie(vbase.ReturnCookie)
	if err != nil {
		return ""
	}
	s.setReturnCookie(w, "", -1)
	b, err := base64.RawURLEncoding.DecodeString(c.Value)
	if err != nil || !vbase.SafeReturn(string(b)) {
		return ""
	}
	return string(b)
}

// entryPage es la pantalla a la que vuelve una entrada que no salió: la invitación desde la que se empezó, si la hay, o
// «Entrar». La galleta no se gasta.
func entryPage(r *http.Request) string {
	if c, err := r.Cookie(vbase.ReturnCookie); err == nil {
		b, err := base64.RawURLEncoding.DecodeString(c.Value)
		if to := string(b); err == nil && vbase.SafeReturn(to) && strings.HasPrefix(to, "/invitacion/") {
			return to
		}
	}
	return "/entrar"
}

// newAccountDest es adónde va una cuenta recién creada: a sus primeros pasos, salvo que venía a abrir algo concreto
// (entonces a Inicio, que la devuelve allí con resumeReturn).
func newAccountDest(r *http.Request) string {
	if _, err := r.Cookie(vbase.ReturnCookie); err == nil {
		return "/"
	}
	return "/bienvenida"
}

// resumeReturn lleva a la dirección recordada a quien acaba de entrar: toda entrada acaba en /proyectos.
func (s *Server) resumeReturn(next func(http.ResponseWriter, *http.Request, store.User)) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		if to := s.takeReturn(w, r); to != "" {
			// La entrada SSO sale del sitio y a esta página se puede haber llegado enviando un formulario (el código de dos pasos).
			if strings.HasPrefix(to, "/sso/") {
				s.leavePage(w, r, to, textos.CuentasEntrarSeguimos.T(r.Context()))
				return
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		next(w, r, u)
	}
}
