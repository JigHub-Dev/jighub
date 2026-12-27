package anfitrion_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/anfitrion"
)

func TestGuardia(t *testing.T) {
	const publica = "https://jighub.ejemplo.test"
	casos := []struct {
		nombre, publica, sitios, metodo, host, ruta string
		pasa                                        bool
	}{
		{"host público", publica, "", "GET", "jighub.ejemplo.test", "/", true},
		{"host público en mayúsculas y con punto", publica, "", "GET", "JigHub.Ejemplo.Test.", "/ajustes", true},
		{"host público con el puerto de https", publica, "", "POST", "jighub.ejemplo.test:443", "/entrar", true},
		{"host ajeno", publica, "", "GET", "paginas-ejemplo.net", "/", false},
		{"subdominio ajeno", publica, "", "GET", "api--equipo.paginas-ejemplo.net", "/entrar", false},
		{"subdominio del propio", publica, "", "GET", "x.jighub.ejemplo.test", "/", false},
		{"otro puerto", publica, "", "GET", "jighub.ejemplo.test:8443", "/", false},
		{"sin host", publica, "", "GET", "", "/", false},
		{"por IP", publica, "", "GET", "10.0.0.7:8080", "/", false},
		{"sonda por IP: listo", publica, "", "GET", "10.0.0.7:8080", "/listo", true},
		{"sonda por IP: salud", publica, "", "HEAD", "10.0.0.7:8080", "/salud", true},
		{"sonda por IP: vida", publica, "", "GET", "10.0.0.7:8080", "/salud/vivo", true},
		{"claves que pide jigd por el nombre del servicio", publica, "", "GET", "jighub:8080", "/.well-known/jwks.json", true},
		{"métricas por el nombre del servicio", publica, "", "GET", "jighub:8080", "/metrics", true},
		{"escribir en una ruta de sonda no es sondear", publica, "", "POST", "paginas-ejemplo.net", "/salud", false},
		{"una ruta que solo empieza como una sonda", publica, "", "GET", "paginas-ejemplo.net", "/salud/x", false},
		{"desde el propio equipo", publica, "", "GET", "127.0.0.1:8081", "/entrar", true},
		{"localhost", publica, "", "GET", "localhost:8080", "/", true},
		{"IPv6 local", publica, "", "GET", "[::1]:8080", "/", true},
		{"un nombre que solo parece local", publica, "", "GET", "localhost.paginas-ejemplo.net", "/", false},
		{"dominio propio con puerto", "https://jighub.empresa.test:8443", "", "GET", "jighub.empresa.test:8443", "/", true},
		{"el mismo sin el puerto", "https://jighub.empresa.test:8443", "", "GET", "jighub.empresa.test", "/", false},
		{"http con puerto", "http://servidor.intranet:8080", "", "GET", "servidor.intranet:8080", "/", true},
		{"IPv6 como dirección pública", "http://[fd00::5]:8080", "", "GET", "[fd00::5]:8080", "/", true},
		{"sitios encendidos: un sitio", publica, "paginas-ejemplo.net", "GET", "api--equipo.paginas-ejemplo.net", "/", true},
		{"sitios encendidos: otro dominio", publica, "paginas-ejemplo.net", "GET", "paginas-viejas.net", "/", false},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			llego := false
			h := anfitrion.Guardia(c.publica, c.sitios, http.HandlerFunc(func(http.ResponseWriter, *http.Request) { llego = true }))
			r := httptest.NewRequest(c.metodo, c.ruta, nil)
			r.Host = c.host
			r.AddCookie(&http.Cookie{Name: "jighub_sesion", Value: "x"})
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if llego != c.pasa {
				t.Fatalf("llegó=%v, quería %v (%d)", llego, c.pasa, w.Code)
			}
			if !c.pasa && (w.Code != http.StatusMisdirectedRequest || !strings.Contains(w.Body.String(), c.publica) || w.Header().Get("Set-Cookie") != "") {
				t.Fatalf("%d %q %v", w.Code, w.Body.String(), w.Header())
			}
		})
	}
}
