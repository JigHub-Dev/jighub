package web

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"jighub/internal/config"
)

func proxies(cidrs ...string) []netip.Prefix {
	var out []netip.Prefix
	for _, c := range cidrs {
		out = append(out, netip.MustParsePrefix(c))
	}
	return out
}

func TestRealIP(t *testing.T) {
	// El proxy declarado es 172.18.0.1 (y ::1 en la misma máquina); 10.0.0.0/8 es la red de la oficina, no un proxy.
	declared := proxies("172.18.0.1/32", "::1/128", "192.0.2.10/32")
	cases := []struct {
		name    string
		Remote  string `json:"-"`
		hdr     map[string][]string
		HeaderV string `json:"-"`
		want    string
	}{
		{"directo, sin cabeceras", "203.0.113.9:5000", nil, "", "203.0.113.9"},
		{"directo desde internet que falsifica X-Forwarded-For", "203.0.113.9:5000", map[string][]string{"X-Forwarded-For": {"1.1.1.1"}}, "", "203.0.113.9"},
		{"directo desde internet que falsifica la cabecera", "203.0.113.9:5000", map[string][]string{"CF-Connecting-IP": {"1.1.1.1"}}, "CF-Connecting-IP", "203.0.113.9"},
		{"directo desde la red interna sin declarar: no se le cree", "10.0.0.5:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7"}}, "", "10.0.0.5"},
		{"vecino del proxy sin declarar", "172.18.0.3:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7"}}, "", "172.18.0.3"},
		{"loopback sin declarar", "127.0.0.1:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7"}}, "", "127.0.0.1"},
		{"proxy declarado, un salto", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7"}}, "", "198.51.100.7"},
		{"quien entra desde la red interna se ve con su dirección", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"10.2.3.4"}}, "", "10.2.3.4"},
		{"el visitante escribe a la izquierda", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"6.6.6.6, 198.51.100.7"}}, "", "198.51.100.7"},
		{"desde la red interna escribe a la izquierda", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"6.6.6.6, 10.2.3.4"}}, "", "10.2.3.4"},
		{"el visitante escribe la dirección del proxy", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"6.6.6.6, 172.18.0.1, 10.2.3.4"}}, "", "10.2.3.4"},
		{"el visitante manda su propia línea de X-Forwarded-For", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"6.6.6.6", "10.2.3.4"}}, "", "10.2.3.4"},
		{"dos proxies declarados en cadena", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"6.6.6.6, 198.51.100.7, 192.0.2.10"}}, "", "198.51.100.7"},
		{"todo son proxies declarados", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"192.0.2.10"}}, "", "172.18.0.1"},
		{"IPv6 por el proxy de la misma máquina", "[::1]:4000", map[string][]string{"X-Forwarded-For": {"2001:db8::7"}}, "", "2001:db8::7"},
		{"proxy escrito como IPv4 en IPv6", "[::ffff:172.18.0.1]:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7"}}, "", "198.51.100.7"},
		{"cadena rota: no adivina", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7, basura"}}, "", "172.18.0.1"},
		{"dirección con puerto: no adivina", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7:80"}}, "", "172.18.0.1"},
		{"proxy sin cabeceras", "172.18.0.1:4000", nil, "", "172.18.0.1"},
		{"cabecera configurada", "172.18.0.1:4000", map[string][]string{"CF-Connecting-IP": {"198.51.100.8"}, "X-Forwarded-For": {"198.51.100.7, 104.16.0.1"}}, "CF-Connecting-IP", "198.51.100.8"},
		{"cabecera repetida: vale la del proxy, la última", "172.18.0.1:4000", map[string][]string{"X-Real-IP": {"6.6.6.6", "10.2.3.4"}}, "X-Real-IP", "10.2.3.4"},
		{"cabecera con lista: vale lo último", "172.18.0.1:4000", map[string][]string{"X-Real-IP": {"6.6.6.6, 10.2.3.4"}}, "X-Real-IP", "10.2.3.4"},
		{"cabecera configurada que falta: no vale X-Forwarded-For", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"6.6.6.6"}}, "X-Real-IP", "172.18.0.1"},
		{"cabecera configurada con basura", "172.18.0.1:4000", map[string][]string{"X-Real-IP": {"basura"}, "X-Forwarded-For": {"6.6.6.6"}}, "X-Real-IP", "172.18.0.1"},
		{"X-Forwarded-For como cabecera configurada salta los proxies", "172.18.0.1:4000", map[string][]string{"X-Forwarded-For": {"198.51.100.7, 192.0.2.10"}}, "X-Forwarded-For", "198.51.100.7"},
	}
	for _, c := range cases {
		r := req("GET", "/", c.Remote, nil)
		for k, vals := range c.hdr {
			for _, v := range vals {
				r.Header.Add(k, v)
			}
		}
		if got := realIP(r, declared, c.HeaderV); got != c.want {
			t.Errorf("%s: %q, esperaba %q", c.name, got, c.want)
		}
	}
}

// Sin JIGHUB_TRUSTED_PROXIES no se cree ninguna cabecera, venga de donde venga.
func TestRealIPWithoutDeclaredProxies(t *testing.T) {
	for _, remote := range []string{"127.0.0.1:1", "[::1]:1", "10.0.0.5:1", "172.18.0.1:1", "192.168.1.1:1", "100.100.1.2:1", "203.0.113.9:1"} {
		r := req("GET", "/", remote, map[string]string{"X-Forwarded-For": "6.6.6.6", "X-Real-IP": "7.7.7.7", "CF-Connecting-IP": "8.8.8.8"})
		for _, header := range []string{"", "X-Real-IP", "CF-Connecting-IP"} {
			if got := realIP(r, nil, header); got != remoteHost(r) {
				t.Errorf("%s con %q: se creyó %q", remote, header, got)
			}
		}
	}
}

func TestClientAddrRewritesRemoteAddr(t *testing.T) {
	s := testServer(config.Config{TrustedProxies: proxies("172.18.0.1/32"), ClientIPHeader: "CF-Connecting-IP"})
	var seen, remote string
	h := s.clientAddr(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { seen, remote = clientIP(r), r.RemoteAddr }))
	h.ServeHTTP(httptest.NewRecorder(), req("GET", "/", "172.18.0.1:7", map[string]string{"CF-Connecting-IP": "2001:db8::8"}))
	if seen != "2001:db8::8" || remote != "[2001:db8::8]:7" {
		t.Fatalf("detrás del proxy: %q %q", seen, remote)
	}
	h.ServeHTTP(httptest.NewRecorder(), req("GET", "/", "172.18.0.9:7", map[string]string{"CF-Connecting-IP": "198.51.100.8"}))
	if seen != "172.18.0.9" || remote != "172.18.0.9:7" {
		t.Fatalf("sin ser el proxy declarado: %q %q", seen, remote)
	}
}
