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

// «esperar …» sigue mientras haya algo pendiente y sale con 0 si pasó, 7 si falló y 9 si se acaba --max.
func TestEsperar(t *testing.T) {
	const (
		nada   = `{"data":[],"next_cursor":null}`
		pend   = `{"data":[{"name":"ci","state":"pending"}]}`
		bien   = `{"data":[{"name":"ci","state":"success"}]}`
		mal    = `{"data":[{"name":"ci","state":"error"}]}`
		visto  = `{"data":[{"id":"r1","state":"ok","reviewer":"ana"}]}`
		reparo = `{"data":[{"id":"r1","state":"concern","reviewer":"ana","open":true}]}`
		sinR   = `{"state":"waiting","retry_after_seconds":60}`
		conR   = `{"state":"answered","answer":"Postgres"}`
		caduca = `{"state":"expired"}`
		no     = `{"can_land":false,"reasons":[{"reason":"Fuera de horario."}]}`
		si     = `{"can_land":true,"reasons":[]}`
		nunca  = `{"can_land":false,"reasons":[{"reason":"Sin permiso."}],"waiting_wont_help":true}`
		fuera  = `403`
	)
	cambio := []string{"cambio", "o/p", "@7"}
	revision := []string{"revision", "o/p", "@7"}
	respuesta := []string{"respuesta", "o/p", "0f2a"}
	turno := []string{"turno", "o/p"}
	for _, c := range []struct {
		nombre  string
		orden   []string
		seguido []string
		sale    int
		dice    string
	}{
		{"cambio en verde", cambio, []string{nada, pend, bien}, salidaBien, "Esperando: ci."},
		{"cambio en rojo", cambio, []string{mal}, salidaRechazo, "Fallan"},
		{"revisado", revision, []string{nada, visto}, salidaBien, "una revisión"},
		{"con reparos", revision, []string{reparo}, salidaRechazo, "@ana"},
		{"respondida", respuesta, []string{sinR, conR}, salidaBien, "Esperando"},
		{"caducada", respuesta, []string{caduca}, salidaRechazo, "sin respuesta"},
		{"turno", turno, []string{no, si}, salidaBien, "Fuera de horario"},
		{"turno que no llega solo", turno, []string{nunca}, salidaRechazo, "Esperar no lo arregla"},
		{"le quitan el acceso", turno, []string{no, fuera}, salidaPermiso, "Fuera de horario"},
	} {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			dato := c.seguido[min(n, len(c.seguido)-1)] // lo último se repite
			n++
			if dato == fuera {
				w.WriteHeader(http.StatusForbidden)
				dato = `{"error":{"code":"forbidden","message":"El token no permite esto."}}`
			}
			_, _ = io.WriteString(w, dato)
		}))
		dir := conSesion(t, srv.URL)
		reloj := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
		var out, errs bytes.Buffer
		args := append(append([]string{"esperar"}, c.orden...), "--max", "2m")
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
