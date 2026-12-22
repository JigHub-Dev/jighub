package netguard

import (
	"context"
	"log/slog"
	"net"
	"net/url"
	"sync"
	"time"
)

// La propia máquina por su dirección pública. Una IP pública del servidor no es de ninguna red privada, pero quien escribe una
// dirección que apunta a ella llega desde dentro a sus puertos: cuenta como interna. Se sabe de dos sitios: las interfaces de
// red de este proceso y lo que resuelve la URL pública de la instalación (detrás de NAT la IP pública no está en ninguna
// interfaz). No se sabe de la IP de salida o de origen que no sea ninguna de las dos (un proxy o una CDN delante, por ejemplo).

const (
	publicTTL     = 5 * time.Minute
	publicRetry   = 30 * time.Second
	lookupTimeout = 5 * time.Second // menor que publicRetry: no se solapan dos renovaciones
)

// Las pruebas los cambian.
var (
	interfaceAddrs = net.InterfaceAddrs
	lookupIP       = net.DefaultResolver.LookupIPAddr
)

// public es lo último que resolvió la URL pública.
var public struct {
	mu    sync.Mutex
	host  string
	ips   []net.IP
	until time.Time
}

var warnInterfaces sync.Once

// SetPublicURL dice cuál es la URL pública de la instalación: lo que resuelva su nombre cuenta como la propia máquina. Resuelve
// ahora y lo repite cada publicTTL, sin hacer esperar a quien conecta. Se llama una vez, al arrancar.
func SetPublicURL(raw string) {
	host := ""
	if u, err := url.Parse(raw); err == nil {
		host = u.Hostname()
	}
	public.mu.Lock()
	public.host, public.ips, public.until = host, nil, time.Now().Add(publicTTL)
	public.mu.Unlock()
	refreshPublic()
}

// refreshPublic resuelve otra vez. Si falla se queda con lo anterior y lo intenta antes.
func refreshPublic() {
	public.mu.Lock()
	host := public.host
	public.mu.Unlock()
	if host == "" {
		return
	}
	var ips []net.IP
	var err error
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), lookupTimeout)
		defer cancel()
		var addrs []net.IPAddr
		addrs, err = lookupIP(ctx, host)
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	public.mu.Lock()
	defer public.mu.Unlock()
	if public.host != host {
		return
	}
	if err != nil || len(ips) == 0 {
		public.until = time.Now().Add(publicRetry)
		slog.Warn("netguard: no se pudo resolver la URL pública; se mantiene lo último que resolvió", "máquina", host, "error", err)
		return
	}
	public.ips, public.until = ips, time.Now().Add(publicTTL)
}

func publicIPs() []net.IP {
	public.mu.Lock()
	never := public.host != "" && public.ips == nil
	public.mu.Unlock()
	if never { // falló al arrancar: quien conecta espera antes que salir sin saber cuál es la propia máquina
		refreshPublic()
	}
	public.mu.Lock()
	defer public.mu.Unlock()
	if public.host != "" && time.Now().After(public.until) {
		public.until = time.Now().Add(publicRetry) // una sola renovación a la vez
		go refreshPublic()
	}
	return public.ips // refreshPublic la sustituye entera, nunca la modifica
}

// own dice si la IP es de esta instalación.
func own(ip net.IP) bool {
	for _, p := range publicIPs() {
		if p.Equal(ip) {
			return true
		}
	}
	addrs, err := interfaceAddrs()
	if err != nil { // no se corta toda la salida por esto, pero tiene que verse
		warnInterfaces.Do(func() {
			slog.Warn("netguard: no se pudieron leer las interfaces de red; una IP pública de este servidor no se reconoce", "error", err)
		})
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
