package imgproxy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/tope"
)

var png = []byte("\x89PNG\r\n\x1a\n0000000000")

func get(p *Proxy, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func TestProxySignsAndServes(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" || r.Header.Get("Referer") != "" {
			t.Error("no se manda nada del lector al origen")
		}
		switch r.URL.Path {
		case "/a.png":
			w.Header().Set("Content-Type", "text/html") // el tipo del origen no cuenta
			_, _ = w.Write(png)
		case "/b.svg":
			_, _ = w.Write([]byte(`<?xml version="1.0"?><!-- c --><svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`))
		case "/mal.html":
			_, _ = w.Write([]byte("<html><script>alert(1)</script>"))
		case "/grande":
			_, _ = w.Write(append(png, make([]byte, maxBytes)...))
		default:
			http.NotFound(w, r)
		}
	}))
	defer origin.Close()
	p := New([]byte("secreto"), true)
	w := get(p, p.URL(origin.URL+"/a.png"))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("png: %d %v", w.Code, w.Header())
	}
	w = get(p, p.URL(origin.URL+"/b.svg"))
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/svg+xml" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("svg: %d %v", w.Code, w.Header())
	}
	for _, path := range []string{"/mal.html", "/grande", "/no"} {
		if w := get(p, p.URL(origin.URL+path)); w.Code == 200 {
			t.Errorf("%s no debe servirse", path)
		}
	}
	// Firma: otra URL con la misma firma, firma vacía o de otra instalación.
	good := p.URL(origin.URL + "/a.png")
	q, _ := url.Parse(good)
	v := q.Query()
	v.Set("u", origin.URL+"/b.svg")
	for _, bad := range []string{Path + "?" + v.Encode(), Path + "?u=" + url.QueryEscape(origin.URL+"/a.png"), New([]byte("otro"), true).URL(origin.URL + "/a.png")} {
		if w := get(p, bad); w.Code != http.StatusForbidden {
			t.Errorf("sin firma válida debe ser 403: %s %d", bad, w.Code)
		}
	}
}

func TestProxyRefusesInternalAndOddAddresses(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write(png) }))
	defer origin.Close()
	strict := New([]byte("s"), false)
	if w := get(strict, strict.URL(origin.URL+"/a.png")); w.Code != http.StatusBadGateway {
		t.Errorf("la red interna no se pide: %d", w.Code)
	}
	for _, raw := range []string{"file:///etc/passwd", "gopher://x", "ftp://x/a", "http://user:pass@example.org/a.png", "//example.org/a", "javascript:alert(1)", ""} {
		if strict.URL(raw) != "" {
			t.Errorf("%q no se puede firmar", raw)
		}
	}
	// Una redirección hacia la red interna tampoco pasa: el control es sobre la dirección a la que de verdad se conecta.
	redir := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
	}))
	defer redir.Close()
	open := New([]byte("s"), true)
	if w := get(open, open.URL(redir.URL)); w.Code != http.StatusBadGateway {
		t.Errorf("metadatos de la nube: %d", w.Code)
	}
}

func TestSniff(t *testing.T) {
	for in, want := range map[string]string{
		"GIF89a...": "image/gif", "\xff\xd8\xff\xe0": "image/jpeg", "RIFF0000WEBPVP8 ": "image/webp",
		"<svg></svg>": "image/svg+xml", "  <!DOCTYPE svg><svg >": "image/svg+xml",
		"<html><svg></svg>": "", "<svgx></svgx>": "", "hola": "",
	} {
		if got := Sniff([]byte(in)); got != want {
			t.Errorf("Sniff(%q) = %q, quería %q", in, got, want)
		}
	}
}

// Sin memoria se contesta que se reintente y no se recuerda como fallo del origen.
func TestProxySinMemoriaNoGuardaElFallo(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(png) }))
	defer origin.Close()
	p := New([]byte("clave"), true)
	path := p.URL(origin.URL + "/a.png")

	before := tope.Heavy
	defer func() { tope.Heavy = before }()
	tope.Heavy = tope.NewMemory(1 << 10)
	ctx := authz.WithActor(tope.WithOrigin(context.Background(), "192.0.2.1"), authz.Anonymous)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
	if w.Code != http.StatusServiceUnavailable && w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("sin memoria: %d", w.Code)
	}
	tope.Heavy = before
	if w := get(p, path); w.Code != http.StatusOK {
		t.Fatalf("después: %d", w.Code)
	}
}

// Las imágenes de este sitio salen como ruta; ninguna forma de escribirlas saca al lector a otro sitio.
func TestOwnImagesSkipTheProxy(t *testing.T) {
	p := New([]byte("secreto"), false)
	p.SetOrigin("https://hub.example")
	for raw, want := range map[string]string{
		"https://hub.example/equipo/jig/crudo/@3/a.png": "/equipo/jig/crudo/@3/a.png",
		"https://HUB.example/insignia.svg?tono=1":       "/insignia.svg?tono=1",
	} {
		if got := p.URL(raw); got != want {
			t.Errorf("%s: %q", raw, got)
		}
	}
	for _, raw := range []string{"https://hub.example//otro.example/x.png", "http://hub.example/a.png", "https://hub.example.otro.example/a.png", "https://hub.example", "https://ana@hub.example/a.png"} {
		if got := p.URL(raw); got != "" && !strings.HasPrefix(got, Path+"?") {
			t.Errorf("%s: %q", raw, got)
		}
	}
}
