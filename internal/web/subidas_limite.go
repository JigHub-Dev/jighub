package web

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/subidas"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// bigBody es desde dónde un cuerpo cuenta como subida para el tope de subidas simultáneas por cuenta.
const bigBody = 64 << 10

// isUpload dice si la petición trae un archivo o un cuerpo grande.
func isUpload(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") || r.ContentLength > bigBody || r.ContentLength < 0
}

// uploadGate deja a cada cuenta (sin sesión, a cada dirección) subir unas pocas cosas a la vez, antes de leer el cuerpo. La API
// lo aplica con su token en sus propias rutas.
func (s *Server) uploadGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isUpload(r) || strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		who := "ip:" + tope.OriginKey(clientIP(r))
		if a, ok := authz.ActorFrom(r.Context()); ok && a.ID != uuid.Nil {
			who = a.ID.String()
		}
		salir, ok := subidas.Cuentas.Entrar(who)
		if !ok {
			w.Header().Set("Retry-After", "10")
			full := subidas.FullIn(r.Context())
			if fromBrowser(r) && !registryPath(r.URL.Path) {
				refuseEarly(w, r, http.StatusTooManyRequests, textos.ErroresSalidaMuchasSubida.T(r.Context()), full, full)
				return
			}
			setNotice(w, r, full)
			http.Error(w, full, http.StatusTooManyRequests)
			return
		}
		defer salir()
		next.ServeHTTP(w, r)
	})
}
