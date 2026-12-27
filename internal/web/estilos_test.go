package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"jighub/internal/web/static"
)

// topeAntesDePintar es el CSS que una página puede llevar dentro, sin comprimir (app.css entera pasa de 300 KB). Si se pasa,
// antes de subirlo conviene ver qué reglas sin clase se han sumado a todas las páginas (internal/web/estilos).
const topeAntesDePintar = 60 << 10

var (
	estiloDentro = regexp.MustCompile(`(?s)<style nonce="([^"]+)">(.*?)</style>`)
	clasesDe     = regexp.MustCompile(` class="([^"]*)"`)
	reglaSuelta  = regexp.MustCompile(`[{}]\.([a-zA-Z][\w-]*)\{`)
)

func TestCadaPaginaLlevaDentroElCSSQueUsa(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	e.cpost(t, "/equipo/jig/issues", url.Values{"titulo": {"asunto"}, "body": {"cuerpo con `codigo`"}})
	css, err := static.Leer("app.css")
	if err != nil {
		t.Fatal(err)
	}
	// Las clases que la hoja pinta por sí solas: si la página usa una, su regla tiene que ir dentro.
	sueltas := map[string]bool{}
	for _, m := range reglaSuelta.FindAllStringSubmatch(string(css), -1) {
		sueltas[m[1]] = true
	}
	hoja := static.URL("app.css")
	enlace := `<link rel="stylesheet" href="` + hoja + `">`
	pide := func(ruta string, cabeceras map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+ruta, nil)
		r.AddCookie(e.cookie)
		for k, v := range cabeceras {
			if k == "Cookie" {
				r.AddCookie(&http.Cookie{Name: "jighub_css", Value: v})
				continue
			}
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, r)
		return w
	}
	for _, ruta := range []string{"/", "/equipo/jig/", "/equipo/jig/archivo/src/a.go", "/equipo/jig/cambio/2", "/equipo/jig/issues/1", "/buscar?q=hola",
		"/equipo/jig/archivo/no-existe.go", "/equipo/jig/issues/999"} {
		estado := http.StatusOK
		if strings.Contains(ruta, "no-existe") || strings.HasSuffix(ruta, "/999") {
			estado = http.StatusNotFound // una página de error también sale con sus estilos
		}
		w := pide(ruta, map[string]string{"Sec-Fetch-Dest": "document"})
		cuerpo := w.Body.String()
		m := estiloDentro.FindStringSubmatch(cuerpo)
		if w.Code != estado || m == nil {
			t.Errorf("%s: código %d (se esperaba %d), con estilos dentro: %v", ruta, w.Code, estado, m != nil)
			continue
		}
		nonce, dentro := m[1], m[2]
		if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "style-src 'self' 'nonce-"+nonce+"';") {
			t.Errorf("%s: la política no deja aplicar el estilo: %s", ruta, csp)
		}
		if len(dentro) > topeAntesDePintar {
			t.Errorf("%s: %d bytes de CSS antes de pintar, el tope son %d", ruta, len(dentro), topeAntesDePintar)
		}
		faltan := map[string]bool{}
		for _, c := range clasesDe.FindAllStringSubmatch(cuerpo, -1) {
			for _, clase := range strings.Fields(c[1]) {
				if sueltas[clase] && !faltan[clase] && !strings.Contains(dentro, "."+clase+"{") {
					faltan[clase] = true
					t.Errorf("%s usa la clase %s y su regla no va dentro", ruta, clase)
				}
			}
		}
		// Con la hoja ya guardada, por htmx o sin navegador, la página sale como siempre.
		for nombre, cabeceras := range map[string]map[string]string{
			"con la hoja en la caché": {"Sec-Fetch-Dest": "document", "Cookie": strings.TrimPrefix(hoja, "/static/")},
			"por htmx":                {"Sec-Fetch-Dest": "empty", "HX-Request": "true", "HX-Boosted": "true"},
			"sin navegador":           nil,
		} {
			if b := pide(ruta, cabeceras).Body.String(); !strings.Contains(b, enlace) || estiloDentro.MatchString(b) {
				t.Errorf("%s %s: tenía que enlazar app.css como siempre", ruta, nombre)
			}
		}
	}
}
