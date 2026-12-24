package config

import (
	"net"
	"net/url"
	"strings"
)

// JigdRemoteURL es la dirección de jig para la red, la que otra máquina usa en `jig login`: JIGHUB_JIGD_PUBLIC_URL (o
// JIGHUB_JIGD_URL) cuando es un https sin ruta que no apunta a la propia máquina. Vale pública o privada: una empresa instala
// jighub en una IP privada o en un dominio `.internal`, así que del tipo de dirección no se deduce que jig esté cerrado. Vacía:
// la instalación no la tiene configurada.
func (c Config) JigdRemoteURL() string {
	raw := c.JigdPublicURL
	if raw == "" {
		raw = c.JigdURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsUnspecified()) {
		return ""
	}
	return raw
}
