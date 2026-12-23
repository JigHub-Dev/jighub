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

// «jh esperar evento» salta lo que no es del tipo pedido y termina con el cursor por el que seguir.
func TestEsperarEvento(t *testing.T) {
	var pedidas []string
	paginas := []string{
		`{"data":[],"next_cursor":"c1"}`,
		`{"data":[{"id":2,"type":"land.created","data":{}}],"next_cursor":"c2"}`,
		`{"data":[{"id":3,"type":"conversation.locked","actor":"","data":{"subject":{"kind":"issue","key":"4"},"url":"https://h/o/p/issues/4"}}],"next_cursor":"c3"}`,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pedidas = append(pedidas, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		i := min(len(pedidas), len(paginas)) - 1
		_, _ = io.WriteString(w, paginas[i])
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)

	reloj := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	var salida, errores bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"esperar", "evento", "o/p", "--tipo", "conversation.*"},
		Entrada: strings.NewReader(""), Salida: &salida, Errores: &errores,
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		},
		Ahora:  func() time.Time { return reloj },
		Dormir: func(_ context.Context, d time.Duration) error { reloj = reloj.Add(d); return nil },
	})
	out, errs := salida.String(), errores.String()
	if code != salidaBien || !strings.Contains(out, "conversation.locked") || !strings.Contains(out, "issue 4") || !strings.Contains(out, "--desde c3") {
		t.Fatalf("%d %q %s", code, out, errs)
	}
	if strings.Contains(out, "land.created") {
		t.Fatalf("lo que no se pidió no sale: %q", out)
	}
	if len(pedidas) != 3 || !strings.Contains(pedidas[0], "start=now") || !strings.Contains(pedidas[2], "cursor=c2") {
		t.Fatalf("pedidas: %v", pedidas)
	}
	if code, _, _ = correr(dir, "esperar", "evento", "o/p", "--tipo", "no vale"); code != salidaUso {
		t.Fatalf("tipo mal escrito: %d", code)
	}
}
