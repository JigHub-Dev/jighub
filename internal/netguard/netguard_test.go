package netguard_test

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"jighub/internal/netguard"
)

func TestInternal(t *testing.T) {
	for _, ip := range []string{"127.0.0.1", "::1", "10.0.0.5", "172.16.3.4", "192.168.1.9", "169.254.169.254", "100.64.0.1", "0.0.0.0",
		"0.1.2.3", "224.0.0.1", "240.0.0.1", "fd00::1", "fe80::1", "::ffff:10.0.0.1", "64:ff9b::7f00:1", "2002:0a00:0001::1"} {
		if !netguard.Internal(net.ParseIP(ip)) {
			t.Errorf("%s es interna", ip)
		}
	}
	for _, ip := range []string{"93.184.216.34", "1.1.1.1", "2606:4700:4700::1111", "64:ff9b::101:101"} {
		if netguard.Internal(net.ParseIP(ip)) {
			t.Errorf("%s es pública", ip)
		}
	}
}

// La comprobación es al conectar, sobre la IP real: da igual lo que se haya validado antes.
func TestClientChecksTheConnectedAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "secreto") }))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	for _, raw := range []string{srv.URL, "http://localhost:" + u.Port()} { // también un nombre que resuelve adentro
		if _, err := netguard.NewClient(netguard.Options{}).Get(raw); !errors.Is(err, netguard.ErrBlocked) {
			t.Errorf("%s: %v", raw, err)
		}
	}
	resp, err := netguard.NewClient(netguard.Options{AllowPrivate: true}).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if _, err := netguard.NewClient(netguard.Options{AllowPrivate: true}).Get("http://169.254.169.254/latest/meta-data"); !errors.Is(err, netguard.ErrBlocked) {
		t.Errorf("el enlace local sigue cerrado: %v", err)
	}
}

// Una redirección a otra máquina no se sigue, así que la credencial no llega allí.
func TestRedirectDoesNotCarryCredentialsAway(t *testing.T) {
	var reached bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dentro" {
			return
		}
		to := other.URL
		if r.URL.Path == "/local" {
			to = "/dentro"
		}
		http.Redirect(w, r, to, http.StatusTemporaryRedirect)
	}))
	defer first.Close()
	c := netguard.NewClient(netguard.Options{AllowPrivate: true, MaxRedirects: 3})
	for path, want := range map[string]int{"/fuera": http.StatusTemporaryRedirect, "/local": http.StatusOK} {
		req, _ := http.NewRequest(http.MethodGet, first.URL+path, nil)
		req.Header.Set("PRIVATE-TOKEN", "glpat-secreto")
		resp, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d, se esperaba %d", path, resp.StatusCode, want)
		}
	}
	if reached {
		t.Error("la redirección a otra máquina se siguió")
	}
	https, _ := url.Parse("https://git.empresa.com/a")
	http1, _ := url.Parse("http://git.empresa.com/a")
	if err := netguard.Redirects(3)(&http.Request{URL: http1}, []*http.Request{{URL: https}}); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("de https a http: %v", err)
	}
}

// El proxy que usa git no conecta adentro, ni por túnel ni en claro, y lo deja dicho.
func TestProxyRefusesInternalAddresses(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "secreto") }))
	defer srv.Close()
	p, err := netguard.StartProxy(false)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	through, _ := url.Parse(p.URL)
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(through)}}
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !p.Blocked() {
		t.Errorf("en claro: %d, bloqueado=%v", resp.StatusCode, p.Blocked())
	}
	if _, err := c.Get("https://" + srv.Listener.Addr().String()); err == nil {
		t.Error("el túnel a la propia máquina se abrió")
	}
}
