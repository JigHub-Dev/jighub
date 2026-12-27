// Package netguard es la única salida de jighub hacia direcciones que escribe una persona (webhooks, inicio de sesión único,
// importaciones y migraciones): un cliente HTTP que se defiende de SSRF.
//
//   - Comprueba la dirección IP a la que de verdad se conecta (net.Dialer.Control), ya resuelto el nombre: un nombre que
//     apunta adentro, o que cambia entre la validación y la conexión (DNS rebinding), tampoco pasa. Vale para cada redirección.
//   - Una redirección a otra máquina, o de https a http, no se sigue: así ninguna credencial viaja donde no debe.
//   - La propia instalación cuenta como interna también por sus direcciones públicas (self.go).
//
// git corre aparte y abre sus propias conexiones: se le da un proxy local (proxy.go) que conecta con el mismo control.
package netguard

import (
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// ErrBlocked es el error de una conexión que la política no permite.
var ErrBlocked = idioma.NuevoError(textos.ProyectoBaseBRedInterna)

var reserved = cidrs("0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "240.0.0.0/4")

var (
	nat64   = cidrs("64:ff9b::/96", "64:ff9b:1::/48")
	sixToV4 = cidrs("2002::/16")
)

func cidrs(list ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(list))
	for _, c := range list {
		_, n, err := net.ParseCIDR(c)
		if err != nil {
			panic("netguard: " + err.Error())
		}
		out = append(out, n)
	}
	return out
}

func in(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

// Internal dice si la IP no es de la Internet pública: la propia máquina (también por sus direcciones públicas), redes
// privadas, enlace local y rangos reservados, también cuando viaja dentro de una dirección IPv6 de transición (NAT64, 6to4).
func Internal(ip net.IP) bool {
	if ip == nil {
		return true
	}
	if ip.To4() == nil {
		if in(ip, nat64) {
			return Internal(net.IP(ip.To16()[12:16]))
		}
		if in(ip, sixToV4) {
			return own(ip) || Internal(net.IP(ip.To16()[2:6]))
		}
	}
	return ip.IsLoopback() || ip.IsPrivate() || forbidden(ip) || in(ip, reserved) || own(ip)
}

// forbidden es lo que no se permite ni en una instalación interna: el enlace local (ahí viven los servicios de metadatos de
// la nube), la dirección sin especificar y la multidifusión.
func forbidden(ip net.IP) bool {
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}

// LocalName dice si el nombre es de la propia máquina o de una red local, para rechazarlo al validar una dirección.
func LocalName(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(host), ".")
	return h == "localhost" || strings.HasSuffix(h, ".localhost") || strings.HasSuffix(h, ".internal") || strings.HasSuffix(h, ".local")
}

// Allowed dice si se puede abrir una conexión a esa IP (la misma regla que aplica Dialer).
func Allowed(ip net.IP, allowPrivate bool) bool {
	return ip != nil && (allowPrivate || !Internal(ip)) && !forbidden(ip)
}

// Dialer conecta solo a lo permitido. allowPrivate abre la propia máquina y las redes privadas (instalaciones internas,
// desarrollo); el enlace local sigue cerrado.
func Dialer(allowPrivate bool) *net.Dialer {
	return &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if !Allowed(net.ParseIP(host), allowPrivate) {
			return ErrBlocked
		}
		return nil
	}}
}

// Topes de lo que contesta el otro lado antes del cuerpo. Sin ellos, Go admite 10 MiB de cabeceras por respuesta, y el otro
// lado puede ser cualquiera: unas pocas peticiones a la vez agotan la memoria.
const (
	MaxResponseHeaderBytes = 64 << 10
	responseHeaderTimeout  = 30 * time.Second
)

// Transport es un transporte HTTP que conecta con Dialer. Solo con allowPrivate usa el proxy del entorno: detrás de uno no se
// sabría a qué dirección se conecta.
func Transport(allowPrivate bool) *http.Transport {
	tr := &http.Transport{DialContext: Dialer(allowPrivate).DialContext, ForceAttemptHTTP2: true, TLSHandshakeTimeout: 5 * time.Second,
		MaxIdleConns: 20, IdleConnTimeout: 30 * time.Second,
		MaxResponseHeaderBytes: MaxResponseHeaderBytes, ResponseHeaderTimeout: responseHeaderTimeout}
	if allowPrivate {
		tr.Proxy = http.ProxyFromEnvironment
	}
	return tr
}

// Redirects es la regla de redirecciones: hasta max saltos, siempre a la misma máquina y sin bajar de https a http. Con lo
// demás se entrega la respuesta de redirección tal cual (quien llama la ve como un estado que no es 200). max 0: ninguna.
func Redirects(max int) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		first := via[0].URL
		if len(via) > max || req.URL.Host != first.Host || (req.URL.Scheme != first.Scheme && req.URL.Scheme != "https") {
			return http.ErrUseLastResponse
		}
		return nil
	}
}

// Options describe un cliente.
type Options struct {
	AllowPrivate bool
	Timeout      time.Duration // de la petición entera; 0: sin tope
	MaxRedirects int           // 0: no se sigue ninguna
}

// NewClient arma el cliente común.
func NewClient(o Options) *http.Client {
	return &http.Client{Transport: Transport(o.AllowPrivate), Timeout: o.Timeout, CheckRedirect: Redirects(o.MaxRedirects)}
}
