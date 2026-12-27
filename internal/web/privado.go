package web

// La puerta del modo privado (internal/politica): sin sesión ni token no se ve nada. authz ya no le da nada a quien es anónimo;
// esto cubre además lo que no pregunta a authz (portada, explorar, perfiles, insignias, tarjetas, feeds, ayuda, listas de la API).
// Con solo un tope de visibilidad tampoco hay nada público: las páginas de persona y de organización piden lo mismo.

import (
	"net/http"
	"path"
	"strings"

	"jighub/internal/notify"
	"jighub/internal/politica"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// privateOpen son las direcciones que se atienden sin sesión también en modo privado: entrar y registrarse, lo que autentica
// cada petición por su cuenta (API con token —ver privateAdmits—, MCP, OAuth, SCIM, registros de paquetes, ganchos) y lo que
// necesitan la infraestructura y la página de entrada.
func privateOpen(p string) bool {
	if clean := path.Clean(p); clean != p && clean+"/" != p {
		return false
	}
	switch p {
	case "/salud", "/listo", "/metrics", "/favicon.ico", "/robots.txt", "/sw.js", "/manifest.webmanifest", "/jwks", "/mcp",
		"/entrar", "/registro", "/recuperar", "/salir", vbase.AnnounceDismissPath, notify.UnsubscribePath, vbase.StatusUnsubPath:
		return true
	}
	for _, prefix := range []string{"/static/", "/pwa/", "/entrar/", "/registro/", "/recuperar/", "/sso/", "/oauth/", "/oidc/",
		"/.well-known/", "/invitacion/", "/legal/", "/scim/", "/hooks/", registryPrefix, ociPrefix} {
		if strings.HasPrefix(p, prefix) {
			return true
		}
	}
	return false
}

// privateAdmits dice si la petición trae con qué identificarse: un token que vale, o la sesión de una persona.
func (s *Server) privateAdmits(r *http.Request) bool {
	if header := r.Header.Get("Authorization"); header != "" {
		// La API contesta ella 401 a un token malo, y jig-project valida el suyo (DPoP de «jig login»).
		if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasSuffix(r.URL.Path, "/.well-known/jig-project") {
			return true
		}
		if _, _, good := s.bearerActor(r); good {
			return true
		}
		if scheme, raw, _ := strings.Cut(header, " "); strings.EqualFold(scheme, "Bearer") && strings.Count(raw, ".") == 2 {
			if _, err := s.exch.PackageActor(r.Context(), strings.TrimSpace(raw)); err == nil { // el trabajo de CI que instala
				return true
			}
		}
		return false
	}
	_, ok := s.currentUser(r)
	return ok
}

// cappedPage pide sesión o token en la página de una organización cuando la instalación tiene una visibilidad máxima: su
// ruta («/{org}») no se distingue por el texto, así que se pone en la ruta. «/orgs/…» y «/u/…» las cubre privateDoor.
func (s *Server) cappedPage(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		most, err := politica.MaxVisibility(r.Context(), s.q)
		if err != nil { // sin saberlo no se enseña nada
			s.logErr(r, err)
			http.Error(w, textos.ProyectoVariosNoComprobarAcceso.T(r.Context()), http.StatusServiceUnavailable)
			return
		}
		if most != politica.Public && !s.privateAdmits(r) {
			w.Header().Set("Cache-Control", "no-store")
			s.toLogin(w, r)
			return
		}
		next(w, r)
	}
}

// privateDoor deja pasar todo con el modo privado apagado; encendido, solo lo de privateOpen y a quien se identifica.
func (s *Server) privateDoor(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if privateOpen(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		private, err := politica.PrivateMode(r.Context(), s.q)
		if err == nil && !private && (strings.HasPrefix(r.URL.Path, "/u/") || strings.HasPrefix(r.URL.Path, "/orgs/")) {
			var most string
			most, err = politica.MaxVisibility(r.Context(), s.q)
			private = most != politica.Public
		}
		if err != nil { // sin saberlo no se enseña nada
			s.logErr(r, err)
			http.Error(w, textos.ProyectoVariosNoComprobarAcceso.T(r.Context()), http.StatusServiceUnavailable)
			return
		}
		if !private || s.privateAdmits(r) {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case strings.HasPrefix(r.URL.Path, "/api/"):
			w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
			s.writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "unauthorized",
				"message": "Esta instalación es privada: manda un token en Authorization: Bearer."}}) // idioma: no
		case r.Header.Get("Authorization") != "":
			w.Header().Set("WWW-Authenticate", `Bearer realm="jighub", error="invalid_token"`)
			http.Error(w, "El token no es válido, venció o se revocó.", http.StatusUnauthorized) // idioma: no
		default:
			s.toLogin(w, r)
		}
	})
}
