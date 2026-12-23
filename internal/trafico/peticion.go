package trafico

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxName es el largo máximo en bytes de una ruta o un dominio (el mismo que exige la tabla).
const maxName = 200

// robots son trozos del agente de usuario de lo que no es una persona mirando.
var robots = []string{"bot", "crawl", "spider", "slurp", "headless", "preview", "monitor", "lighthouse", "scrapy", "phantomjs",
	"curl", "wget", "python", "httpclient", "http-client", "facebookexternalhit", "pingdom", "uptime"}

// Robot dice si el agente de usuario es evidentemente un programa. Todos los navegadores corrientes empiezan por «Mozilla/».
func Robot(agent string) bool {
	a := strings.ToLower(agent)
	if !strings.HasPrefix(a, "mozilla/") && !strings.HasPrefix(a, "opera/") {
		return true
	}
	for _, r := range robots {
		if strings.Contains(a, r) {
			return true
		}
	}
	return false
}

// FromPerson dice si la petición es de una persona que abre una página: no cuentan los programas, lo que lleva token, los
// refrescos y trozos de htmx o de fetch, ni las cargas por adelantado. Seguir un enlace con hx-boost sí es abrir una página.
func FromPerson(r *http.Request) bool {
	if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" {
		return false
	}
	boosted := r.Header.Get("HX-Boosted") == "true"
	if !boosted {
		if r.Header.Get("HX-Request") != "" {
			return false
		}
		if mode := r.Header.Get("Sec-Fetch-Mode"); mode != "" && mode != "navigate" {
			return false
		}
	}
	for _, h := range []string{"Sec-Purpose", "Purpose", "X-Moz"} {
		if strings.Contains(strings.ToLower(r.Header.Get(h)), "prefetch") {
			return false
		}
	}
	return !Robot(r.UserAgent())
}

// Page es la ruta dentro del proyecto, recortada a lo que cabe. Nunca es vacía: el nombre vacío es «otras».
func Page(path, base string) string {
	p := strings.Map(func(c rune) rune {
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(strings.TrimPrefix(path, base), ""))
	if p == "" {
		return "/"
	}
	if len(p) > maxName {
		cut := maxName
		for cut > 0 && !utf8.RuneStart(p[cut]) {
			cut--
		}
		p = p[:cut]
	}
	return p
}

// hostname saca el nombre de «host», «host:puerto» o una dirección completa.
func hostname(s string) string {
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return ""
		}
		s = u.Hostname()
	} else if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	return strings.TrimSuffix(strings.ToLower(s), ".")
}

// Referrer deja de la cabecera Referer solo el dominio: nunca la ruta ni la consulta. Devuelve vacío si es el propio (o un
// subdominio suyo), una IP, un nombre de una sola palabra o algo que no es una dirección web.
func Referrer(raw string, own ...string) string {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if len(host) > maxName || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
		return ""
	}
	for _, c := range host {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '.' && c != '-' && c != '_' {
			return ""
		}
	}
	for _, o := range own {
		if o = hostname(o); o != "" && (host == o || strings.HasSuffix(host, "."+o)) {
			return ""
		}
	}
	return host
}
