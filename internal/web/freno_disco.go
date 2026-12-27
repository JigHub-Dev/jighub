package web

// El freno del disco casi lleno (authz/disco.go) para todo lo que llega por HTTP: web, API y MCP. Está en un solo sitio y cierra
// por omisión: cualquier petición que escribe se rechaza, salvo entrar y salir, cuidar la seguridad de la cuenta, borrar o cortar
// algo, moderar y administrar la instalación. Una ruta nueva queda frenada sin que nadie se acuerde. Los trabajos de fondo que
// escriben miran authz.DiskFull por su cuenta.

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/web/vistas/vbase"
)

// fullDiskOpen son las rutas (y lo que cuelga de ellas) para entrar, salir, la seguridad y la administración.
var fullDiskOpen = []string{
	"/entrar", "/salir", "/recuperar", "/sso", "/dispositivo", notify.UnsubscribePath, vbase.StatusUnsubPath,
	"/oauth/token", "/oauth/revoke", "/oauth/introspect", "/oauth/device_authorization",
	vbase.ConfirmPath, "/ajustes/seguridad", "/ajustes/dos-pasos", "/ajustes/sesiones", "/orgs/{org}/seguridad",
	"/admin", "/moderacion", "/orgs/{org}/moderacion", "/{org}/{proj}/moderacion",
}

// fullDiskExact son rutas sueltas de lo mismo: quitar acceso, esconder o cortar.
var fullDiskExact = []string{
	"/oauth/authorize", "/u/{handle}/bloquear", "/orgs/{org}/visibilidad", "/{org}/{proj}/ajustes/visibilidad", "/{org}/{proj}/dejar",
	"/{org}/{proj}/comentarios/{id}/ocultar", "/{org}/{proj}/comentarios/{id}/quitar-imagenes", "/{org}/{proj}/wiki/-/imagen/{id}/ocultar", "/{org}/{proj}/conversacion/bloqueo",
	"/ajustes/agentes/{handle}/estado", "/orgs/{org}/agentes/{handle}/estado", "/orgs/{org}/miembros/{uid}/rol", "/agentes/{handle}/contener",
}

// fullDiskVerbs son las últimas palabras de las rutas que borran, cortan o cambian un secreto.
var fullDiskVerbs = []string{"borrar", "quitar", "revocar", "eliminar", "descartar", "cancelar", "desactivar", "retirar", "rotar", "secreto", "activo", "pausar"}

// diskGate rechaza, con el disco casi lleno, lo que escribiría.
func (s *Server) diskGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions,
			!authz.DiskFull(), s.runsOnFullDisk(r):
			next.ServeHTTP(w, r)
		default:
			s.refuseFullWrite(w, r)
		}
	})
}

// runsOnFullDisk dice si esta petición que escribe entra igual.
func (s *Server) runsOnFullDisk(r *http.Request) bool {
	p := r.URL.Path
	switch {
	case r.Method == http.MethodDelete:
		return true
	case strings.HasPrefix(p, "/api/"): // en `commits` entra solo lo que borra: lo mira la propia ruta
		pattern := s.api.Pattern(r)
		return strings.HasSuffix(pattern, "/webhooks/{id}/rotate-secret") || strings.HasSuffix(pattern, "/projects/{org}/{project}/commits")
	case p == "/mcp": // cada herramienta pasa otra vez por aquí al llamar a la API (mcp.go)
		return true
	case strings.HasPrefix(p, "/scim/"): // dar de baja cuentas; el alta mira el disco por su cuenta
		return true
	}
	// Por el patrón de la ruta y no por la dirección: un proyecto llamado «borrar» no abre nada.
	_, pattern := s.muxFor(r).Handler(r)
	if _, path, ok := strings.Cut(pattern, " "); ok {
		pattern = path
	}
	if pattern == "" { // no hay tal ruta: contestará que no existe
		return true
	}
	if slices.Contains(fullDiskExact, pattern) || slices.Contains(fullDiskVerbs, pattern[strings.LastIndex(pattern, "/")+1:]) {
		return true
	}
	return slices.ContainsFunc(fullDiskOpen, func(open string) bool { return pattern == open || strings.HasPrefix(pattern, open+"/") })
}

func (s *Server) refuseFullWrite(w http.ResponseWriter, r *http.Request) {
	if r.Body != nil { // que quien sube un archivo reciba la respuesta y no un corte de conexión
		_, _ = io.Copy(io.Discard, io.LimitReader(r.Body, 32<<20))
	}
	switch {
	case strings.HasPrefix(r.URL.Path, "/api/"):
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"code": "disk_full", "message": apiSpoken(r, http.StatusServiceUnavailable, authz.DiskFullMessage)}})
	case wantsJSON(r):
		s.writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": apiSpoken(r, http.StatusServiceUnavailable, authz.DiskFullMessage)})
	default:
		pg := vbase.Page{Title: "Disco casi lleno"}
		if u, ok := s.currentUser(r); ok {
			pg = s.pageFor(w, r, u, pg.Title, "proyectos")
		}
		s.render(w, r, http.StatusServiceUnavailable, vbase.FullPage(pg))
	}
}
