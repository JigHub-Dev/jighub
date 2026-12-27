// Package anfitrion rechaza lo que llega a jighub por un nombre que no es el suyo. Un proxy que mande otro dominio a jighub
// (el de los sitios con su bloque puesto y JIGHUB_SITES_DOMAIN quitada, uno viejo, un comodín de más) serviría ahí la web
// entera, con sesiones, en un origen que jighub no trata como propio. No depende de que quien instala se acuerde de nada.
package anfitrion

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/sites"
	"jighub/internal/textos"
)

// sondas son las rutas que se piden por una dirección interna: las de salud (por IP o por el nombre del servicio), las
// métricas (Prometheus, con su token) y las claves públicas, que jigd pide dentro de la red. Ninguna usa sesión.
var sondas = map[string]bool{"/salud": true, "/salud/vivo": true, "/listo": true, "/metrics": true, "/.well-known/jwks.json": true}

// Publico dice si host (la cabecera Host) es el de la dirección pública, con su puerto. El puerto propio del esquema puede
// ir o no; otro distinto tiene que coincidir.
func Publico(publica, host string) bool {
	u, err := url.Parse(publica)
	if err != nil || u.Host == "" {
		return false
	}
	puerto := "80"
	if u.Scheme == "https" {
		puerto = "443"
	}
	return normal(u.Host, puerto) == normal(host, puerto)
}

// normal deja «nombre:puerto» en minúsculas, sin el punto final y con el puerto aunque sea el de siempre.
func normal(host, puerto string) string {
	nombre, p, err := net.SplitHostPort(host)
	if err != nil {
		nombre, p = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"), puerto
	}
	return net.JoinHostPort(strings.ToLower(strings.TrimSuffix(nombre, ".")), p)
}

// delEquipo dice si el nombre es el de la propia máquina. Un navegador solo lo manda si alguien escribió esa dirección, así
// que no abre nada a otro dominio. No se mira la IP de la conexión: con el proxy en la misma máquina, todo llega de ella.
func delEquipo(host string) bool {
	nombre, _, err := net.SplitHostPort(host)
	if err != nil {
		nombre = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	if strings.EqualFold(nombre, "localhost") {
		return true
	}
	ip := net.ParseIP(nombre)
	return ip != nil && ip.IsLoopback()
}

// Guardia contesta 421 a lo que no venga por el host de publica ni, con sitios encendidos, por el de sitios. Las sondas
// (GET o HEAD) y lo pedido a la propia máquina pasan.
func Guardia(publica, sitios string, siguiente http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, deSitios := sites.HostLabel(r.Host, sitios)
		sonda := (r.Method == http.MethodGet || r.Method == http.MethodHead) && sondas[r.URL.Path]
		if deSitios || sonda || Publico(publica, r.Host) || delEquipo(r.Host) {
			siguiente.ServeHTTP(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", "text/plain; charset=utf-8")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusMisdirectedRequest)
		ctx := idioma.ConPeticion(r.Context(), idioma.DelNavegador("", r.Header.Get("Accept-Language")))
		_, _ = io.WriteString(w, textos.ProyectoBaseAAnfitrion.T(ctx, publica)+"\n")
	})
}
