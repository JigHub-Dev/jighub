package web

import (
	"net/http"
	"strings"

	"jighub/internal/avisoref"
	"jighub/internal/web/vistas/vbase"
)

// Abrir un aviso sin sesión: los enlaces de los avisos, al teléfono y por correo, llevan avisoref.Mark. Con ella y sin sesión,
// lo que respondería «No encontramos esa página» manda directo a entrar y de vuelta. Se decide solo por la marca y la falta de
// sesión, así que la respuesta es la misma exista o no lo pedido, y una página que se ve sin sesión no pide nada: ahí no se
// llega (docs/COMUNIDAD-WEB.md, «Lo que no se ve»).

// plainNotice quita la marca a quien tiene sesión: la petición es la de siempre. Sin sesión se queda, para que sobreviva a las
// redirecciones (la barra final, un nombre que cambió) hasta notFound o toLogin.
func (s *Server) plainNotice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.Contains(r.URL.RawQuery, avisoref.Mark+"=") {
			if clean, _, marked := avisoref.Unmarked(*r.URL); marked {
				if _, logged := s.currentUser(r); logged {
					r = r.WithContext(r.Context())
					r.URL = &clean
				}
			}
		}
		next.ServeHTTP(w, r)
	})
}

// askedURI es la dirección pedida, a la que volver después de entrar: sin la marca del aviso y con su ancla. fromNotice dice si
// la traía.
func askedURI(r *http.Request) (to string, fromNotice bool) {
	clean, frag, marked := avisoref.Unmarked(*r.URL)
	to = clean.RequestURI()
	if frag != "" {
		to += "#" + frag
	}
	return to, marked
}

// noticeToLogin manda a entrar a quien llega de un aviso sin sesión; false si no es el caso y sigue la respuesta de siempre.
func (s *Server) noticeToLogin(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	to, fromNotice := askedURI(r)
	if !fromNotice || !vbase.SafeReturn(to) {
		return false
	}
	if _, logged := s.currentUser(r); logged {
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, vbase.LoginHref(to), http.StatusSeeOther)
	return true
}
