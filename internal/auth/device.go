package auth

import (
	"context"
	"net/netip"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Device es lo que se puede decir de un cliente a partir de su user agent: familia de navegador y sistema operativo. No pretende
// ser un detector completo: basta para que una persona reconozca «Firefox en Windows» entre sus sesiones y para distinguir un
// dispositivo de otro. El user agent lo manda el cliente, así que no es una prueba de nada: es una pista.
type Device struct {
	Browser string // familia: Chrome, Firefox, Safari, Edge, Opera, Samsung Internet, Vivaldi, curl, …
	Version string // versión mayor del navegador, si se reconoce
	OS      string // Windows, macOS, Linux, Android, iOS, iPadOS, ChromeOS
	Mobile  bool
}

// Label es el texto legible: «Firefox 131 en Windows».
func (d Device) Label() string {
	b := d.Browser
	if d.Version != "" {
		b += " " + d.Version
	}
	if d.OS == "" {
		return b
	}
	return b + " en " + d.OS
}

// DeviceLabelIn es una etiqueta guardada (Device.Label, en español) en el idioma de ctx.
func DeviceLabelIn(ctx context.Context, stored string) string {
	if idioma.Actual(ctx) == idioma.ES {
		return stored
	}
	browser, system, onSystem := strings.Cut(stored, " en ")
	for _, x := range []idioma.Texto{textos.CuentasEntrarNavegadorDesconocido, textos.CuentasEntrarClienteGo, textos.CuentasEntrarVistaWeb} {
		if rest, ok := strings.CutPrefix(browser, x.En(idioma.ES)); ok {
			browser = x.T(ctx) + rest
		}
	}
	if !onSystem {
		return browser
	}
	return textos.CuentasEntrarNavegadorEn.T(ctx, browser, system)
}

// Family es la parte estable del dispositivo (sin versión): sirve para la huella, que no debe cambiar con cada actualización.
func (d Device) Family() string { return d.Browser + "|" + d.OS }

const unknownBrowser = "Navegador desconocido"

// browserTokens va de lo más específico a lo más general: Edge, Opera y otros dicen también «Chrome» y «Safari».
var browserTokens = []struct{ token, name string }{
	{"EdgA/", "Edge"}, {"EdgiOS/", "Edge"}, {"Edg/", "Edge"}, {"Edge/", "Edge"},
	{"OPR/", "Opera"}, {"OPT/", "Opera"}, {"Opera/", "Opera"},
	{"SamsungBrowser/", "Samsung Internet"},
	{"Vivaldi/", "Vivaldi"},
	{"DuckDuckGo/", "DuckDuckGo"},
	{"FxiOS/", "Firefox"}, {"Firefox/", "Firefox"},
	{"CriOS/", "Chrome"}, {"Chromium/", "Chromium"}, {"Chrome/", "Chrome"},
}

// ParseDevice reconoce el navegador y el sistema operativo de un user agent. Lo que no reconoce queda vacío o como desconocido.
func ParseDevice(ua string) Device {
	ua = strings.TrimSpace(ua)
	d := Device{Browser: unknownBrowser}
	if ua == "" {
		return d
	}
	for _, b := range browserTokens {
		if v, ok := versionAfter(ua, b.token); ok {
			d.Browser, d.Version = b.name, v
			break
		}
	}
	if d.Browser == unknownBrowser {
		switch {
		case strings.Contains(ua, "Safari/"):
			d.Browser = "Safari"
			d.Version, _ = versionAfter(ua, "Version/")
		case strings.HasPrefix(ua, "curl/"):
			d.Browser = "curl"
			d.Version, _ = versionAfter(ua, "curl/")
		case strings.HasPrefix(ua, "Go-http-client/"):
			d.Browser = "Cliente Go"
			d.Version, _ = versionAfter(ua, "Go-http-client/")
		case strings.Contains(ua, "AppleWebKit/"): // una vista web de una aplicación
			d.Browser = "Vista web"
		}
	}
	d.OS, d.Mobile = parseOS(ua)
	if !d.Mobile && strings.Contains(ua, " Mobile") {
		d.Mobile = true
	}
	return d
}

func parseOS(ua string) (string, bool) {
	switch {
	case strings.Contains(ua, "Windows"):
		return "Windows", false
	case strings.Contains(ua, "Android"):
		return "Android", true
	case strings.Contains(ua, "iPhone") || strings.Contains(ua, "iPod"):
		return "iOS", true
	case strings.Contains(ua, "iPad"):
		return "iPadOS", true
	case strings.Contains(ua, "CrOS"):
		return "ChromeOS", false
	case strings.Contains(ua, "Macintosh") || strings.Contains(ua, "Mac OS X"):
		return "macOS", false
	case strings.Contains(ua, "Linux") || strings.Contains(ua, "X11"):
		return "Linux", false
	}
	return "", false
}

// versionAfter devuelve la versión mayor que sigue a token («Chrome/131.0.0.0» da «131»).
func versionAfter(ua, token string) (string, bool) {
	i := strings.Index(ua, token)
	if i < 0 {
		return "", false
	}
	rest := ua[i+len(token):]
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	return rest[:n], true
}

// NetPrefix devuelve la red de una IP: /24 en IPv4 y /48 en IPv6 («203.0.113.0/24»). Vacío si no es una IP.
func NetPrefix(ip string) string {
	a, err := netip.ParseAddr(strings.TrimSpace(ip))
	if err != nil {
		return ""
	}
	a = a.Unmap()
	bits := 48
	if a.Is4() {
		bits = 24
	}
	p, err := a.Prefix(bits)
	if err != nil {
		return ""
	}
	return p.String()
}

// Fingerprint es la huella de un dispositivo para «¿ya había entrado desde aquí?»: familia de navegador, sistema operativo y red.
func Fingerprint(d Device, ip string) string {
	net := NetPrefix(ip)
	if net == "" {
		net = "sin-red"
	}
	return d.Family() + "|" + net
}
