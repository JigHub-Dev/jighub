package web

import (
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/web/vistas/vbase"
)

// Recargar (o volver a) una página pintada por un formulario hace que el navegador pida con GET una dirección que solo
// admite POST. En vez de «Method Not Allowed», se le lleva a la página del formulario. Nada se ejecuta, y el destino sale
// solo de las rutas registradas y del Referer de este sitio: no mira datos, así que no dice si algo existe o se puede ver.

// machinePaths son las direcciones que usan programas: siguen respondiendo 405 aunque pidan HTML.
var machinePaths = []string{"/api/", "/mcp", "/v1/", "/scim/", "/registry/", "/v2/", "/hooks/", "/oauth/token", "/oauth/revoke",
	"/oauth/introspect", "/oauth/register", "/oauth/device_authorization"}

func machinePath(p string) bool {
	for _, m := range machinePaths {
		if strings.HasPrefix(p, m) {
			return true
		}
	}
	return false
}

// formPage dice a dónde llevar a un navegador que pide con GET una dirección que solo admite POST.
func (s *Server) formPage(r *http.Request) (string, bool) {
	if r.Method != http.MethodGet || !strings.Contains(r.Header.Get("Accept"), "text/html") || machinePath(r.URL.Path) {
		return "", false
	}
	if !strings.HasPrefix(s.patternFor(r, http.MethodPost, r.URL), "POST ") || s.isPage(r, r.URL) {
		return "", false
	}
	// La página desde la que se envió. No valen las que devuelven sola a la persona a donde iba (entrar, confirmar y
	// cualquiera con «volver»), porque darían vueltas.
	if ref, err := url.Parse(s.refererPath(r, "")); err == nil && ref.Path != "" && ref.Path != "/" && ref.Path != r.URL.Path &&
		ref.Path != vbase.ConfirmPath && !strings.HasPrefix(ref.Path, "/entrar") && ref.Path != "/registro" &&
		!ref.Query().Has("volver") && !machinePath(ref.Path) && s.isPage(r, ref) {
		return ref.RequestURI(), true
	}
	// Sin ella, el primer padre que sea una página.
	segs := strings.Split(strings.Trim(r.URL.EscapedPath(), "/"), "/")
	for i := len(segs) - 1; i > 0; i-- {
		parent := "/" + strings.Join(segs[:i], "/")
		for _, p := range []string{parent, parent + "/"} {
			if u, err := url.Parse(p); err == nil && vbase.SafeReturn(p) && s.isPage(r, u) {
				return p, true
			}
		}
	}
	return "/", true
}

// patternFor es la ruta que atendería ese método sobre u ("" si ninguna).
func (s *Server) patternFor(r *http.Request, method string, u *url.URL) string {
	q := r.Clone(r.Context())
	q.Method, q.URL = method, u
	_, pattern := s.muxFor(q).Handler(q)
	return pattern
}

// isPage dice si u se puede abrir con GET. No cuentan las rutas de «no existe», ni un comodín que solo recoge de rebote
// la dirección de un formulario (GET …/issues/{n} frente a POST …/issues/lote).
func (s *Server) isPage(r *http.Request, u *url.URL) bool {
	get := s.patternFor(r, http.MethodGet, u)
	if get == "" || strings.Contains(get, "{rest...}") {
		return false
	}
	post := s.patternFor(r, http.MethodPost, u)
	if !strings.HasPrefix(post, "POST ") {
		return true
	}
	// El envío sin barra final (…/eliminar) lo recoge la pantalla …/eliminar/{path...} con la ruta vacía: no es su página.
	if base, ok := strings.CutSuffix(strings.TrimPrefix(get, "GET "), "/{path...}"); ok && post == "POST "+base {
		return false
	}
	return !moreLiteral(post, get)
}

// moreLiteral dice si post nombra con letras algún tramo que get solo recoge con un comodín de un tramo.
func moreLiteral(post, get string) bool {
	_, post, _ = strings.Cut(post, " ")
	_, get, _ = strings.Cut(get, " ")
	gs := strings.Split(get, "/")
	for i, p := range strings.Split(post, "/") {
		if i >= len(gs) {
			break
		}
		g := gs[i]
		wild := strings.HasPrefix(g, "{") && g != "{$}" && !strings.HasSuffix(g, "...}")
		if wild && p != "" && !strings.HasPrefix(p, "{") {
			return true
		}
	}
	return false
}
