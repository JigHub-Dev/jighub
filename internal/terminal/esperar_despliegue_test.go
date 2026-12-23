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

// Un guion espera a poder empezar (o, con --fin, a que acabe) y no sigue con lo que ya está en curso o rechazado.
func TestEsperarDespliegue(t *testing.T) {
	const (
		pedido  = `{"id":"0f2a","state":"pedido","approvals":1,"approvals_required":2}`
		ventana = `{"id":"0f2a","state":"autorizado","waiting":"Todavía no puede empezar: fuera de la ventana."}`
		listo   = `{"id":"0f2a","state":"autorizado"}`
		curso   = `{"id":"0f2a","state":"en_curso"}`
		bien    = `{"id":"0f2a","state":"correcto"}`
		no      = `{"id":"0f2a","state":"rechazado"}`
	)
	for _, c := range []struct {
		nombre  string
		fin     bool
		seguido []string
		sale    int
		dice    string
	}{
		{"aprobado tras esperar", false, []string{pedido, ventana, listo}, salidaBien, "1 de 2"},
		{"rechazado", false, []string{pedido, no}, salidaRechazo, "rechazado"},
		{"ya lo aplica otro", false, []string{curso}, salidaRechazo, "Ya está en curso"},
		{"hasta el final", true, []string{listo, curso, bien}, salidaBien, "que termine"},
		{"sin decidir", false, []string{pedido}, salidaPlazo, "Se acabó el tiempo"},
	} {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, c.seguido[min(n, len(c.seguido)-1)])
			n++
		}))
		dir := conSesion(t, srv.URL)
		reloj := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		args := []string{"esperar", "despliegue", "o/p", "0f2a", "--max", "2m"}
		if c.fin {
			args = append(args, "--fin")
		}
		var out, errs bytes.Buffer
		code := Ejecutar(context.Background(), Entorno{Args: args,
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
