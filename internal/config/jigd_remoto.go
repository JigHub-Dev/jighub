package config

import (
	"net"
	"net/url"
	"strings"
)

// JigdRemoteURL es la dirección a la que otra máquina puede hacer `jig login`: JIGHUB_JIGD_PUBLIC_URL (o JIGHUB_JIGD_URL) cuando es un
// https sin ruta que no apunta a esta máquina ni a una red interna. Vacía: jigd no está expuesto.
func (c Config) JigdRemoteURL() string {
	raw := c.JigdPublicURL
	if raw == "" {
		raw = c.JigdURL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsLoopback() || ip.IsPrivate() || ip.IsUnspecified() || ip.IsLinkLocalUnicast() {
			return ""
		}
		return raw
	}
	// Un nombre sin punto es el de un servicio dentro de compose o del clúster.
	if !strings.Contains(host, ".") {
		return ""
	}
	for _, internal := range []string{".localhost", ".local", ".internal"} {
		if strings.HasSuffix(host, internal) {
			return ""
		}
	}
	return raw
}
