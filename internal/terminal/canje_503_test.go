package terminal

// Con el servidor cargado el canje de «jh jig» contesta 503: se espera su Retry-After y se repite, con pocos intentos y un tope.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestJhJigEsperaAnteUn503EnElCanje(t *testing.T) {
	const s = time.Second
	casos := []struct {
		nombre string
		fallos int // canjes que contestan 503 antes de salir bien
		espera string
		sale   int
		canjes int
		pausas []time.Duration
		dice   string
		noJig  bool
	}{
		{"se pasa", 2, "5", salidaBien, 3, []time.Duration{5 * s, 5 * s}, "se repite en 5 s", false},
		{"sigue", 99, "5", salidaServidor, 5, []time.Duration{5 * s, 5 * s, 5 * s, 5 * s}, "no se arrancó", true},
		{"tope total", 99, "20", salidaServidor, 3, []time.Duration{20 * s, 20 * s}, "Espera 20 s", true},
		{"espera larga", 99, "120", salidaServidor, 1, nil, "Espera 120 s", true},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			a := nuevoAgenteDePrueba(t)
			var pruebas []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/oauth/token" {
					pruebas = append(pruebas, r.Header.Get("DPoP"))
					if len(pruebas) <= c.fallos {
						w.Header().Set("Content-Type", "application/json")
						w.Header().Set("Retry-After", c.espera)
						w.WriteHeader(http.StatusServiceUnavailable)
						_, _ = io.WriteString(w, `{"error":{"code":"unavailable","message":"Ocupado."}}`)
						return
					}
				}
				a.sirve(w, r)
			}))
			t.Cleanup(srv.Close)
			a.url = srv.URL
			var pausas []time.Duration
			a.dormir = func(ctx context.Context, d time.Duration) error {
				if d > time.Minute { // la renovación del token: espera a que jig termine
					<-ctx.Done()
					return ctx.Err()
				}
				pausas = append(pausas, d)
				return nil
			}
			code, todo := a.corre(tokenAgente, nil)
			if code != c.sale || len(pruebas) != c.canjes || !slices.Equal(pausas, c.pausas) || !strings.Contains(todo, c.dice) || a.arrancoJig() == c.noJig {
				t.Fatalf("sale %d, canjes %d, pausas %v, jig %v\n%s", code, len(pruebas), pausas, a.arrancoJig(), todo)
			}
			slices.Sort(pruebas)
			if len(slices.Compact(pruebas)) != c.canjes {
				t.Error("se repitió una prueba DPoP")
			}
		})
	}
}
