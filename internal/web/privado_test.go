package web

import "testing"

// Lo que se atiende sin sesión en modo privado: entrar, lo que autentica por su cuenta y la infraestructura. Nada de contenido.
func TestPrivateModeOpenPaths(t *testing.T) {
	for p, open := range map[string]bool{
		"/entrar": true, "/entrar/inicio": true, "/registro/cuenta": true, "/oauth/token": true, "/.well-known/oauth-authorization-server": true,
		"/static/app.css": true, "/salud": true, "/scim/v2/Users": true, "/registry/npm/x": true, "/mcp": true, "/invitacion/abc": true,
		"/": false, "/ayuda": false, "/buscar": false, "/equipo": false, "/equipo/proyecto": false, "/u/ana": false, "/temas.atom": false,
		"/sitemap.xml": false, "/tarjeta.png": false, "/api/v1/projects": false, "/entrarx": false, "/static/../equipo/proyecto": false,
		"/equipo/proyecto/.well-known/jig-project": false,
	} {
		if got := privateOpen(p); got != open {
			t.Errorf("%s: %v", p, got)
		}
	}
}
