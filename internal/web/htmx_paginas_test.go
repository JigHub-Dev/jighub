package web

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/imgproxy"
)

// El ataque: un enlace a un archivo de otra persona, seguido con hx-boost, traía marcado con hx-* que htmx pintaba.
const htmxAtaque = `<div hx-post="/ajustes/tokens" hx-trigger="load">x</div>`

func pideHandler(t *testing.T, method, url string, hx bool, h http.HandlerFunc, extra ...string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://localhost:8080"+url, nil)
	if hx {
		r.Header.Set("HX-Request", "true")
	}
	for i := 0; i+1 < len(extra); i += 2 {
		r.Header.Set(extra[i], extra[i+1])
	}
	w := httptest.NewRecorder()
	compress(htmxOnlyPages(h)).ServeHTTP(w, r)
	return w
}

func sirve(status int, ct, disposition string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ct != "" {
			w.Header().Set("Content-Type", ct)
		}
		if disposition != "" {
			w.Header().Set("Content-Disposition", disposition)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, htmxAtaque+strings.Repeat(" ", 2000))
	}
}

func TestHTMXNeverReceivesContentThatIsNotAPage(t *testing.T) {
	for _, c := range []struct{ name, ct, disposition string }{
		{"crudo", "text/plain; charset=utf-8", ""},
		{"svg", "image/svg+xml", ""},
		{"binario", "application/octet-stream", `attachment; filename="x"`},
		{"json", "application/json", ""},
		{"feed", "application/atom+xml", ""},
		{"página descargada", "text/html; charset=utf-8", `attachment; filename="x.html"`},
		{"sin tipo", "", ""},
		{"parecido", "text/htmlx", ""},
	} {
		for _, status := range []int{200, 206} {
			w := pideHandler(t, "GET", "/o/p/crudo/x.txt?descargar=1", true, sirve(status, c.ct, c.disposition), "Accept-Encoding", "gzip")
			h := w.Header()
			if w.Code != 200 || w.Body.Len() != 0 {
				t.Errorf("%s (%d): salió %d con %d bytes: %q", c.name, status, w.Code, w.Body.Len(), w.Body.String()[:min(w.Body.Len(), 80)])
			}
			if h.Get("HX-Redirect") != "/o/p/crudo/x.txt?descargar=1" || h.Get("Content-Disposition") != "" || h.Get("Cache-Control") != "no-store" ||
				!strings.Contains(strings.Join(h.Values("Vary"), ","), "HX-Request") {
				t.Errorf("%s (%d): cabeceras %v", c.name, status, h)
			}
		}
		// Sin htmx llega como siempre, y la copia del navegador no vale para una petición de htmx.
		w := pideHandler(t, "GET", "/o/p/crudo/x.txt", false, sirve(200, c.ct, c.disposition))
		if w.Code != 200 || !strings.HasPrefix(w.Body.String(), htmxAtaque) || w.Header().Get("HX-Redirect") != "" || !strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "HX-Request") {
			t.Errorf("%s sin htmx: %d %v", c.name, w.Code, w.Header())
		}
	}
}

func TestHTMXReceivesPagesErrorsAndEmptyAnswers(t *testing.T) {
	for _, c := range []struct {
		status int
		ct     string
	}{{200, "text/html; charset=utf-8"}, {422, "text/html; charset=utf-8"}, {422, "text/plain; charset=utf-8"}, {404, "text/plain"}, {503, "application/json"}} {
		w := pideHandler(t, "GET", "/o/p", true, sirve(c.status, c.ct, ""))
		if w.Code != c.status || !strings.HasPrefix(w.Body.String(), htmxAtaque) || w.Header().Get("HX-Redirect") != "" {
			t.Errorf("%d %s: %d %v", c.status, c.ct, w.Code, w.Header())
		}
	}
	for _, status := range []int{200, 201, 204} {
		w := pideHandler(t, "POST", "/o/p", true, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("HX-Trigger", "hecho")
			w.WriteHeader(status)
		})
		if w.Code != status || w.Header().Get("HX-Trigger") != "hecho" || w.Header().Get("HX-Redirect") != "" || w.Header().Get("HX-Refresh") != "" {
			t.Errorf("respuesta vacía %d: %d %v", status, w.Code, w.Header())
		}
	}
}

func TestHTMXRefusalDoesNotRepeatWritesNorLeaveTheSite(t *testing.T) {
	w := pideHandler(t, "POST", "/o/p/x", true, sirve(200, "text/plain", ""))
	if w.Body.Len() != 0 || w.Header().Get("HX-Refresh") != "true" || w.Header().Get("HX-Redirect") != "" {
		t.Errorf("escritura: %v %q", w.Header(), w.Body.String())
	}
	for _, path := range []string{"//otro.sitio/x.txt", "///otro.sitio", `/%5Cotro.sitio`} {
		w := pideHandler(t, "GET", path, true, sirve(200, "text/plain", ""))
		if to := w.Header().Get("HX-Redirect"); !strings.HasPrefix(to, "/") || strings.HasPrefix(to, "//") || strings.HasPrefix(to, `/\`) {
			t.Errorf("%s redirige fuera: %q", path, to)
		}
	}
	// Ni 304 ni rangos: con ellos el navegador pondría un cuerpo guardado.
	w = pideHandler(t, "GET", "/o/p/crudo/x", true, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("If-None-Match") != "" || r.Header.Get("Range") != "" || r.Header.Get("If-Modified-Since") != "" {
			t.Errorf("llegan condicionales a una petición de htmx: %v", r.Header)
		}
		sirve(200, "text/plain", "")(w, r)
	}, "If-None-Match", `"x"`, "Range", "bytes=1-", "If-Modified-Since", "Mon, 21 Dec 2026 10:00:00 GMT")
	if w.Header().Get("HX-Redirect") == "" {
		t.Errorf("sin redirección: %v", w.Header())
	}
}

// /img trae SVG de fuera: un <svg> con hx-* dentro no puede llegar a htmx.
func TestHTMXRequestToProxiedImageHasNoContent(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg"><foreignObject><div hx-get="/x" hx-trigger="load"></div></foreignObject></svg>`)
	}))
	defer origin.Close()
	p := imgproxy.New([]byte("secreto"), true)
	url := p.URL(origin.URL + "/a.svg")
	w := pideHandler(t, "GET", url, true, p.ServeHTTP)
	if w.Code != 200 || w.Body.Len() != 0 || w.Header().Get("HX-Redirect") != url {
		t.Errorf("img con htmx: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
	// La copia que el navegador guarda un día al verla en un comentario no vale para htmx.
	if w := pideHandler(t, "GET", url, false, p.ServeHTTP); w.Code != 200 || !strings.Contains(w.Body.String(), "<svg") ||
		!strings.Contains(strings.Join(w.Header().Values("Vary"), ","), "HX-Request") {
		t.Errorf("img sin htmx: %d %v", w.Code, w.Header())
	}
}
