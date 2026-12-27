package web

import (
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"jighub/internal/authz"
)

// La IP del cliente se decide en un solo sitio: clientAddr, la capa de fuera, la deja en RemoteAddr y de ahí la leen
// todos (límites por dirección, sesiones, auditoría, API, /mcp, SSO, SCIM, OAuth y registros). Nadie más mira las
// cabeceras de reenvío para saber quién llama. docs/SEGURIDAD.md, «IP real».

// clientAddr sustituye RemoteAddr por la IP del cliente. /metrics sigue cerrado: con proxy lleva cabeceras de reenvío.
func (s *Server) clientAddr(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.warnUndeclaredProxy(r)
		ip := realIP(r, s.cfg.TrustedProxies, s.cfg.ClientIPHeader)
		if _, port, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			r.RemoteAddr = net.JoinHostPort(ip, port)
		} else {
			r.RemoteAddr = ip
		}
		// El origen lo lee authz para las redes de cada organización (redes.go), y lo que rechace queda anotado al acabar.
		ctx := authz.WithOrigin(r.Context(), ip)
		defer s.auditNetworkRejections(ctx, ip)
		defer s.auditSSOTokenRejections(ctx, ip)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// realIP devuelve la IP del cliente: la de la conexión, salvo que venga de un proxy declarado
// (JIGHUB_TRUSTED_PROXIES). Entonces vale lo que añadió ese proxy: la cabecera de JIGHUB_CLIENT_IP_HEADER si la hay o,
// si no, la última dirección de X-Forwarded-For que no sea de un proxy declarado. Lo que queda más a la izquierda lo
// pudo escribir el visitante. Ante la duda, la de la conexión.
func realIP(r *http.Request, proxies []netip.Prefix, header string) string {
	host := remoteHost(r)
	peer, ok := parseIP(host)
	if !ok || !isProxy(proxies, peer) {
		return host
	}
	if header != "" && !strings.EqualFold(header, "X-Forwarded-For") {
		// La última aparición: si la cabecera llega repetida, delante va la que mandó el visitante.
		if vals := r.Header.Values(header); len(vals) > 0 {
			last := vals[len(vals)-1]
			if ip, ok := parseIP(last[strings.LastIndexByte(last, ',')+1:]); ok {
				return ip.String()
			}
		}
		return host
	}
	chain := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(chain) - 1; i >= 0; i-- {
		ip, ok := parseIP(chain[i])
		if !ok {
			return host // cadena rota: no adivinar
		}
		if !isProxy(proxies, ip) {
			return ip.String()
		}
	}
	return host
}

func remoteHost(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// parseIP lee una dirección sola, sin puerto; una IPv4 escrita como IPv6 (::ffff:a.b.c.d) queda como IPv4.
func parseIP(s string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(strings.TrimSpace(s))
	if err != nil {
		return netip.Addr{}, false
	}
	return a.WithZone("").Unmap(), true
}

// isProxy dice si la dirección es de un proxy declarado.
func isProxy(proxies []netip.Prefix, a netip.Addr) bool {
	for _, p := range proxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// warnUndeclaredProxy avisa una vez cuando parece haber delante un proxy sin declarar: entonces todos se ven con su
// dirección y comparten los frenos. Solo si quien conecta es de una red privada o de esta máquina: desde internet
// cualquiera manda esas cabeceras.
func (s *Server) warnUndeclaredProxy(r *http.Request) {
	if r.Header.Get("X-Forwarded-For") == "" && (s.cfg.ClientIPHeader == "" || r.Header.Get(s.cfg.ClientIPHeader) == "") {
		return
	}
	a, ok := parseIP(remoteHost(r))
	if !ok || isProxy(s.cfg.TrustedProxies, a) || !(a.IsLoopback() || a.IsPrivate() || a.IsLinkLocalUnicast()) {
		return
	}
	s.proxyWarned.Do(func() {
		slog.Warn("llegan cabeceras de reenvío desde una dirección que no está en JIGHUB_TRUSTED_PROXIES y no se creen: "+
			"si es tu proxy, decláralo; mientras tanto quienes entran por él comparten los frenos por dirección", "dirección", a.String()) // idioma: no
	})
}
