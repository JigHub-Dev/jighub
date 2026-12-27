package terminal

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

// Cada envío recibe el siguiente paso del guion: «corte» tira la conexión, «429/7» es un estado con su Retry-After, «ocupado»
// es el 409 de un envío que aún se atiende y «ok» sale bien. El último paso se repite.
func TestReintentos(t *testing.T) {
	const vacia = `{"data":[],"next_cursor":null}`
	comentar := []string{"issue", "comentar", "o/p", "1", "--texto", "hola"}
	unir := []string{"api", "/projects/o/p/proposals/1/merge", "--metodo", "POST", "--datos", `{"version":1}`}
	leer := []string{"api", "/projects/o/p/issues"}
	casos := []struct {
		nombre string
		args   []string
		guion  []string
		sale   int
		envios int
		pausas []time.Duration
		dice   string
		clave  string // «» sin clave; «*» una al azar, la misma en todos los envíos
	}{
		{"429 corto", leer, []string{"429/2", "ok"}, salidaBien, 2, []time.Duration{2 * time.Second}, "se repite en 2 s", ""},
		{"503 que sigue", leer, []string{"503/5"}, salidaServidor, 6, segundos(5, 5, 5, 8, 7), "Espera 5 s", ""},
		{"503 largo", leer, []string{"503/31"}, salidaServidor, 1, nil, "Espera 31 s", ""},
		{"429 largo", leer, []string{"429/31"}, salidaServidor, 1, nil, "Espera 31 s", ""},
		{"503 sin Retry-After", leer, []string{"503/"}, salidaServidor, 7, segundos(1, 2, 4, 8, 8, 7), "no contesta (503)", ""},
		{"corte al leer", leer, []string{"corte", "ok"}, salidaBien, 2, []time.Duration{time.Second}, "Falló la red", ""},
		{"solo cortes", leer, []string{"corte"}, salidaServidor, 7, segundos(1, 2, 4, 8, 8, 7), "sigue sin contestar", ""},
		{"creación cortada", comentar, []string{"corte", "ocupado", "ok"}, salidaBien, 3, []time.Duration{time.Second, 5 * time.Second}, "todavía se está atendiendo", "*"},
		{"creación que no se aclara", comentar, []string{"corte", "ocupado"}, salidaServidor, 6, segundos(1, 5, 5, 8, 8), "No se sabe si llegó", "*"},
		{"creación con 429", comentar, []string{"429/1", "ok"}, salidaBien, 2, []time.Duration{time.Second}, "más despacio", "*"},
		{"clave de quien llama", []string{"api", "/projects/o/p/issues", "--metodo", "POST", "--datos", `{}`, "--clave-idempotencia", "k-1"},
			[]string{"corte", "ok"}, salidaBien, 2, []time.Duration{time.Second}, "Falló la red", "k-1"},
		{"escritura cortada", unir, []string{"corte", "ok"}, salidaServidor, 1, nil, "No se sabe si llegó", ""},
		{"escritura con 429", unir, []string{"429/1", "ok"}, salidaServidor, 1, nil, "Espera 1 s", ""},
		// El de un límite de peticiones se niega sin atender: se repite cualquiera, aunque pida la ventana entera.
		{"escritura frenada por el límite", unir, []string{"cupo", "ok"}, salidaBien, 2, []time.Duration{time.Minute}, "más despacio", ""},
		{"borrado con 503", []string{"api", "/projects/o/p/issues/1", "--metodo", "DELETE"}, []string{"503/1", "ok"}, salidaServidor, 1, nil, "Espera 1 s", ""},
	}
	for _, c := range casos {
		var claves []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			paso := c.guion[min(len(claves), len(c.guion)-1)]
			claves = append(claves, r.Header.Get("Idempotency-Key"))
			_, _ = io.Copy(io.Discard, r.Body)
			switch paso {
			case "ok":
				_, _ = io.WriteString(w, vacia)
			case "cupo":
				w.Header().Set("Retry-After", "60")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = io.WriteString(w, `{"error":{"code":"rate_limited","message":"Límite.","details":{"scope":"token","limit_per_minute":600}}}`)
			case "corte":
				panic(http.ErrAbortHandler)
			case "ocupado":
				w.Header().Set("Retry-After", "5")
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, `{"error":{"code":"request_in_progress","message":"Aún."}}`)
			default:
				estado, espera, _ := strings.Cut(paso, "/")
				if espera != "" {
					w.Header().Set("Retry-After", espera)
				}
				if estado == "429" {
					w.WriteHeader(http.StatusTooManyRequests)
				} else {
					w.WriteHeader(http.StatusServiceUnavailable)
				}
			}
		}))
		dir := conSesion(t, srv.URL)
		var pausas []time.Duration
		var out, errs bytes.Buffer
		code := Ejecutar(context.Background(), Entorno{Args: c.args, Entrada: strings.NewReader(""), Salida: &out, Errores: &errs,
			Var: func(k string) string {
				if k == variableConfig {
					return dir
				}
				return ""
			}, Maquina: "prueba", Sistema: "prueba",
			Dormir: func(_ context.Context, d time.Duration) error { pausas = append(pausas, d); return nil }})
		srv.Close()
		if code != c.sale || len(claves) != c.envios || !slices.Equal(pausas, c.pausas) || !strings.Contains(errs.String(), c.dice) {
			t.Errorf("%s: sale %d, envíos %d, pausas %v\n%s%s", c.nombre, code, len(claves), pausas, out.String(), errs.String())
			continue
		}
		quiero := c.clave
		if quiero == "*" {
			quiero = claves[0]
			if quiero == "" {
				t.Errorf("%s: sin clave", c.nombre)
			}
		}
		for _, k := range claves {
			if k != quiero {
				t.Errorf("%s: claves %q", c.nombre, claves)
				break
			}
		}
	}
}

func segundos(n ...int) (d []time.Duration) {
	for _, s := range n {
		d = append(d, time.Duration(s)*time.Second)
	}
	return d
}

func TestEsCreacion(t *testing.T) {
	for ruta, quiero := range map[string]bool{
		"/api/v1/projects/o/p/issues":                   true,
		"/api/v1/projects/o/p/issues/7/comments":        true,
		"/api/v1/projects/o/p/commits":                  true,
		"/api/v1/orgs/o/projects/empty":                 true,
		"/api/v1/orgs/o/milestones":                     true,
		"/api/v1/projects/o/p/proposals/1/revert":       true,
		"/api/v1/projects/o/p/releases/v1/discussion":   true,
		"/api/v1/projects/o/p/issues/bulk":              false,
		"/api/v1/projects/o/p/proposals/1/merge":        false,
		"/api/v1/projects/o/p/releases/v1/assets/a.zip": false,
		"/api/v1/projects/o/p/webhooks/x/rotate-secret": false,
		"/api/v1/user/token/rotate":                     false,
		"/oauth/token":                                  false,
	} {
		if got := esCreacion(ruta); got != quiero {
			t.Errorf("%s: %v", ruta, got)
		}
	}
}
