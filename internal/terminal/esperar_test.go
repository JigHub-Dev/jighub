package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// «propuesta esperar» sigue mientras haya algo pendiente o no lleguen comprobaciones, y sale según lo que quede.
func TestPropuestaEsperar(t *testing.T) {
	const (
		espera = `{"number":3,"version":1,"state":"open","checks":[{"name":"aplica","state":"ok"},{"name":"verde","state":"pending"}]}`
		verde  = `{"number":3,"version":1,"state":"open","checks":[{"name":"aplica","state":"ok"},{"name":"verde","state":"ok"},{"name":"zonas","state":"info"}]}`
		roja   = `{"number":3,"version":1,"state":"open","checks":[{"name":"verde","state":"fail","detail":"una prueba"}]}`
		otra   = `{"number":3,"version":2,"state":"open","checks":[{"name":"verde","state":"ok"}]}`
		vacia  = `{"number":3,"version":1,"state":"open"}`
	)
	for _, c := range []struct {
		nombre  string
		seguido []string
		sale    int
		dice    string
	}{
		{"acaba en verde", []string{espera, espera, verde}, salidaBien, "Esperando: verde."},
		{"falla", []string{espera, roja}, salidaRechazo, "Fallan comprobaciones: verde."},
		{"versión nueva", []string{espera, otra}, salidaChoque, "versión 2"},
		{"sin comprobaciones no es verde", []string{vacia}, salidaOtro, "sigue pendiente"},
		{"se acaba el plazo", []string{espera}, salidaOtro, "Pasaron 2 minutos"},
	} {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, c.seguido[min(n, len(c.seguido)-1)]) // la última se repite
			n++
		}))
		dir := conSesion(t, srv.URL)
		reloj := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		var out, errs bytes.Buffer
		code := Ejecutar(context.Background(), Entorno{Args: []string{"propuesta", "esperar", "o/p", "3", "--plazo", "2"},
			Entrada: strings.NewReader(""), Salida: &out, Errores: &errs,
			Var: func(k string) string {
				if k == variableConfig {
					return dir
				}
				return ""
			},
			Ahora:  func() time.Time { return reloj },
			Dormir: func(_ context.Context, d time.Duration) error { reloj = reloj.Add(d); return nil },
		})
		if code != c.sale || !strings.Contains(errs.String(), c.dice) {
			t.Errorf("%s: %d\n%s%s", c.nombre, code, out.String(), errs.String())
		}
		srv.Close()
	}
}
