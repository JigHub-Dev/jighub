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

// `jh eventos` pide lo propio o lo de un proyecto y termina diciendo con qué cursor seguir.
func TestEventos(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/user/events":
			_, _ = io.WriteString(w, `{"data":[{"id":"7","kind":"mencion","state":"nueva","title":"te mencionan","project":"o/p","count":1,"updated_at":"2026-12-23T10:00:00Z"}],"next_cursor":"abc"}`)
		case "/api/v1/projects/o/p/events":
			_, _ = io.WriteString(w, `{"data":[{"id":12,"type":"issue.opened","actor":"ana","title":"Nuevo","data":{"number":3},"created_at":"2026-12-23T10:00:00Z"}],"next_cursor":"def"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	for _, c := range []struct {
		args []string
		ve   []string
	}{
		{[]string{"eventos"}, []string{"[7]", "te mencionan", "Para seguir: eventos --cursor abc"}},
		{[]string{"eventos", "--proyecto", "o/p"}, []string{"[12]", "@ana", "#3", "Para seguir: eventos --proyecto o/p --cursor def"}},
	} {
		code, out, errs := correr(dir, c.args...)
		if code != salidaBien {
			t.Fatal(c.args, code, errs)
		}
		for _, want := range c.ve {
			if !strings.Contains(out, want) {
				t.Errorf("%v: falta %q en %q", c.args, want, out)
			}
		}
	}
	if code, _, _ := correr(dir, "eventos", "--desde-ahora", "--cursor", "abc"); code != salidaUso {
		t.Errorf("desde-ahora con cursor: %d", code)
	}
}

// `jh eventos --seguir` imprime según llega, sigue desde el último cursor, no repregunta enseguida cuando el servidor no
// aguardó, y para al pasar --max.
func TestEventosSeguir(t *testing.T) {
	var vistas []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/user/events" {
			http.NotFound(w, r)
			return
		}
		vistas = append(vistas, r.URL.RawQuery)
		if len(vistas) == 1 {
			_, _ = io.WriteString(w, `{"data":[{"id":"7","kind":"mencion","title":"te mencionan"}],"next_cursor":"c1"}`)
			return
		}
		_, _ = io.WriteString(w, `{"data":[],"next_cursor":"c2"}`)
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	reloj := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	var out, errs bytes.Buffer
	code := Ejecutar(context.Background(), Entorno{Args: []string{"eventos", "--seguir", "--max", "25s"}, Entrada: strings.NewReader(""), EntradaEsTerminal: true,
		Salida: &out, Errores: &errs, Maquina: "prueba", Sistema: "prueba",
		Var: func(k string) string {
			if k == variableConfig {
				return dir
			}
			return ""
		},
		Ahora:  func() time.Time { return reloj },
		Dormir: func(_ context.Context, d time.Duration) error { reloj = reloj.Add(d); return nil },
	})
	if code != salidaBien || !strings.Contains(out.String(), "te mencionan") || strings.Contains(out.String(), "Nada nuevo") ||
		!strings.Contains(errs.String(), "eventos --seguir --cursor c2") {
		t.Fatalf("%d\n%s%s", code, out.String(), errs.String())
	}
	if want := []string{"wait=25", "cursor=c1&wait=25", "cursor=c2&wait=15", "cursor=c2&wait=5"}; !slices.Equal(vistas, want) {
		t.Errorf("peticiones: %q", vistas)
	}
	if code, _, _ := correr(dir, "eventos", "--max", "1m"); code != salidaUso {
		t.Errorf("--max sin --seguir: %d", code)
	}
}
