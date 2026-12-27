package terminal

// El servidor de mentira aplica la escritura y corta o pierde la respuesta: repetir a ciegas la aplicaría dos veces.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// reinicio deja pasar los envíos al servidor salvo mientras está parado: los primeros `antes` pasan, los `negados` siguientes
// no llegan a conectar.
type reinicio struct {
	mu                     sync.Mutex
	antes, negados, vistos int
}

func (x *reinicio) RoundTrip(r *http.Request) (*http.Response, error) {
	x.mu.Lock()
	x.vistos++
	negado := x.vistos > x.antes && x.vistos <= x.antes+x.negados
	x.mu.Unlock()
	if negado {
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
	}
	return http.DefaultTransport.RoundTrip(r)
}

// aplica es el servidor que hace lo que le piden. El guion dice qué contesta a cada envío: «corte», «proxy» (502 con la
// página de un proxy), «dudoso» (503 de jighub que no sabe si se hizo), «no-se-hizo» y «ok». Con la misma Idempotency-Key no
// aplica dos veces.
type aplica struct {
	mu       sync.Mutex
	guion    []string
	envios   int
	aplicado int
	claves   map[string]bool
}

func (a *aplica) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.Copy(io.Discard, r.Body)
	a.mu.Lock()
	paso := a.guion[min(a.envios, len(a.guion)-1)]
	a.envios++
	if r.Method != http.MethodGet && paso != "no-se-hizo" {
		if k := r.Header.Get("Idempotency-Key"); k == "" || !a.claves[k] {
			a.aplicado++
			if a.claves == nil {
				a.claves = map[string]bool{}
			}
			a.claves[k] = true
		}
	}
	a.mu.Unlock()
	w.Header().Set("Connection", "close") // en una conexión reutilizada, Go repite solo un GET cortado
	switch paso {
	case "corte":
		panic(http.ErrAbortHandler)
	case "proxy":
		w.WriteHeader(http.StatusBadGateway)
		_, _ = io.WriteString(w, "<html>Bad Gateway</html>")
	case "dudoso":
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"code":"unavailable","message":"No.","applied":"unknown","retry":{"safe":false}}}`)
	case "no-se-hizo":
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, `{"error":{"code":"server_busy","message":"Ocupado.","applied":"no","retry":{"safe":true}}}`)
	default:
		_, _ = io.WriteString(w, `{"data":[],"next_cursor":null}`)
	}
}

func correrEnReinicio(t *testing.T, dir string, rt http.RoundTripper, entrada string, args ...string) (int, string, string, time.Duration) {
	t.Helper()
	var mu sync.Mutex
	var dormido time.Duration
	var out, errs bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: args, Entrada: strings.NewReader(entrada), Salida: &out, Errores: &errs,
		Transporte: rt, Maquina: "prueba", Sistema: "prueba",
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		},
		Dormir: func(_ context.Context, d time.Duration) error {
			mu.Lock()
			defer mu.Unlock()
			dormido += d
			return nil
		}})
	return code, out.String(), errs.String(), dormido
}

func TestUnReinicioNoDuplicaEscrituras(t *testing.T) {
	unir := []string{"api", "/projects/o/p/proposals/1/merge", "--metodo", "POST", "--datos", `{"version":1}`}
	borrar := []string{"api", "/projects/o/p/issues/1", "--metodo", "DELETE"}
	comentar := []string{"issue", "comentar", "o/p", "1", "--texto", "hola"}
	leer := []string{"api", "/projects/o/p/issues"}
	const siempre = 1000
	casos := []struct {
		nombre         string
		args           []string
		guion          []string
		antes, negados int
		sale           int
		envios         int // los que llegaron al servidor
		aplicado       int
		dormido        time.Duration
		dice, noDice   string
	}{
		{"escritura aplicada y cortada", unir, []string{"corte", "ok"}, 0, 0, salidaServidor, 1, 1, 0, "No se sabe si llegó", ""},
		{"escritura aplicada y 502 del proxy", unir, []string{"proxy", "ok"}, 0, 0, salidaServidor, 1, 1, 0, "No se sabe si llegó", "<html>"},
		{"borrado aplicado y cortado", borrar, []string{"corte", "ok"}, 0, 0, salidaServidor, 1, 1, 0, "No se sabe si llegó", ""},
		{"creación dudosa", comentar, []string{"dudoso", "ok"}, 0, 0, salidaServidor, 1, 1, 0, "Puede que sí se haya aplicado", ""},
		{"creación aplicada y cortada", comentar, []string{"corte", "ok"}, 0, 0, salidaBien, 2, 1, time.Second, "Falló la red", ""},
		{"creación aplicada y 502 del proxy", comentar, []string{"proxy", "ok"}, 0, 0, salidaBien, 2, 1, time.Second, "se repite", ""},
		{"creación aplicada y el servidor no vuelve", comentar, []string{"corte"}, 1, siempre, salidaServidor, 1, 1, 30 * time.Second, "No se sabe si llegó", ""},
		{"escritura sin conectar", unir, []string{"ok"}, 0, 3, salidaBien, 1, 1, 7 * time.Second, "se repite", ""},
		{"escritura sin conectar y luego cortada", unir, []string{"corte"}, 0, 2, salidaServidor, 1, 1, 3 * time.Second, "No se sabe si llegó", ""},
		{"escritura y el servidor no vuelve", unir, []string{"ok"}, 0, siempre, salidaServidor, 0, 0, 30 * time.Second, "sigue sin contestar", "No se sabe si llegó"},
		{"escritura que no se hizo", unir, []string{"no-se-hizo", "ok"}, 0, 0, salidaBien, 2, 1, 2 * time.Second, "se repite", ""},
		{"lectura en un reinicio", leer, []string{"proxy", "corte", "ok"}, 0, 2, salidaBien, 3, 0, 15 * time.Second, "se repite", ""},
		{"lectura y el servidor no vuelve", leer, []string{"proxy"}, 0, 0, salidaServidor, 7, 0, 30 * time.Second, "El servidor no contesta (502)", "<html>"},
	}
	for _, c := range casos {
		t.Run(c.nombre, func(t *testing.T) {
			a := &aplica{guion: c.guion}
			srv := httptest.NewServer(a)
			defer srv.Close()
			code, out, errs, dormido := correrEnReinicio(t, conSesion(t, srv.URL), &reinicio{antes: c.antes, negados: c.negados}, "", c.args...)
			if code != c.sale || a.envios != c.envios || a.aplicado != c.aplicado || dormido != c.dormido {
				t.Errorf("sale %d, envíos %d, aplicado %d, dormido %v\n%s%s", code, a.envios, a.aplicado, dormido, out, errs)
			}
			if !strings.Contains(errs, c.dice) || (c.noDice != "" && strings.Contains(out+errs, c.noDice)) {
				t.Errorf("dice:\n%s", errs)
			}
		})
	}
}

func TestUnaSubidaSoloSeRepiteSiNoConecto(t *testing.T) {
	archivo := filepath.Join(t.TempDir(), "a.bin")
	if err := os.WriteFile(archivo, []byte("contenido"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		guion           string
		negados, envios int
		dormido         time.Duration
	}{{"corte", 0, 1, 0}, {"proxy", 0, 1, 0}, {"no-se-hizo", 0, 1, 0}, {"corte", 2, 1, 3 * time.Second}} {
		a := &aplica{guion: []string{c.guion}}
		srv := httptest.NewServer(a)
		code, _, errs, dormido := correrEnReinicio(t, conSesion(t, srv.URL), &reinicio{negados: c.negados}, "",
			"version", "subir", "o/p", "v1", archivo)
		srv.Close()
		if code != salidaServidor || a.envios != c.envios || dormido != c.dormido {
			t.Errorf("%s/%d: sale %d, envíos %d, dormido %v\n%s", c.guion, c.negados, code, a.envios, dormido, errs)
		}
	}
}

func TestElPuenteMCPNoRepiteHerramientasQueEscriben(t *testing.T) {
	var mu sync.Mutex
	llegan := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		cuerpo := string(raw)
		que, id := "otro", ""
		for _, q := range []string{"initialize", "tools/list", `"leer"`, `"escribir"`, `"escribir_502"`} {
			if strings.Contains(cuerpo, q) && !strings.Contains(cuerpo, "notifications/") {
				que = q
			}
		}
		for _, n := range []string{"1", "2", "3", "4", "5"} {
			if strings.Contains(cuerpo, `"id":`+n+`,`) {
				id = n
			}
		}
		mu.Lock()
		llegan[que]++
		veces := llegan[que]
		mu.Unlock()
		resultado := `{"content":[]}`
		switch que {
		case "otro":
			w.WriteHeader(http.StatusAccepted)
			return
		case "initialize":
			if veces == 1 {
				w.WriteHeader(http.StatusBadGateway)
				return
			}
			resultado = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"mentira","version":"1"}}`
		case "tools/list":
			resultado = `{"tools":[{"name":"leer","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},` +
				`{"name":"escribir","inputSchema":{"type":"object"}},{"name":"escribir_502","inputSchema":{"type":"object"}}]}`
		case `"leer"`:
			if veces == 1 {
				panic(http.ErrAbortHandler)
			}
		case `"escribir"`:
			panic(http.ErrAbortHandler)
		case `"escribir_502"`:
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`+id+`,"result":`+resultado+`}`)
	}))
	defer srv.Close()

	llamada := func(id, nombre string) string {
		return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"` + nombre + `","arguments":{}}}` + "\n"
	}
	// La entrada llega a trozos para que «tools/list» esté contestado antes de la primera llamada.
	r, w := io.Pipe()
	go func() {
		_, _ = io.WriteString(w, saludoMCP+`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n")
		for {
			mu.Lock()
			listo := llegan["tools/list"] > 0
			mu.Unlock()
			if listo {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, llamada("3", "leer")+llamada("4", "escribir")+llamada("5", "escribir_502"))
		_ = w.Close()
	}()
	var out, errs bytes.Buffer
	dir := conSesion(t, srv.URL)
	code := Ejecutar(context.Background(), Entorno{Args: []string{"mcp"}, Entrada: r, Salida: &out, Errores: &errs, Maquina: "prueba", Sistema: "prueba",
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		},
		Dormir: func(context.Context, time.Duration) error { return nil }})
	if code != salidaBien {
		t.Fatal(errors.New(errs.String()))
	}
	for que, quiero := range map[string]int{"initialize": 2, `"leer"`: 2, `"escribir"`: 1, `"escribir_502"`: 1} {
		if llegan[que] != quiero {
			t.Errorf("%s llegó %d veces, no %d\n%s", que, llegan[que], quiero, errs.String())
		}
	}
	res := respuestasMCP(t, out.String())
	if !strings.Contains(res["3"], `"result"`) || !strings.Contains(res["4"], "No se sabe si llegó") ||
		!strings.Contains(res["5"], "El servidor no contesta (502)") || !strings.Contains(res["5"], "No se sabe si llegó") {
		t.Errorf("respuestas: %v", res)
	}
}
