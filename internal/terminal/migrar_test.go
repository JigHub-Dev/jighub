package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMigrarPideLoQueDicenSusOpciones(t *testing.T) {
	var pedidos []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cuerpo, _ := io.ReadAll(r.Body)
		pedidos = append(pedidos, r.Method+" "+r.URL.Path+" "+string(cuerpo))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"00000000-0000-0000-0000-000000000001","source":"github.com/acme/app","state":"queued","url":"https://hub.test/migraciones/1","pieces":[],"notes":[]}`))
	}))
	defer srv.Close()
	dir := conSesion(t, srv.URL)
	code, out, errs := correr(dir, "migrar", "acme/app", "github", "acme/app", "--piezas", "labels,issues", "--solo-abiertos")
	if code != 0 || !strings.Contains(out, "en cola") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	if len(pedidos) != 1 || !strings.HasPrefix(pedidos[0], "POST /api/v1/projects/acme/app/migrations ") ||
		!strings.Contains(pedidos[0], `"pieces":["labels","issues"]`) || !strings.Contains(pedidos[0], `"open_only":true`) {
		t.Fatalf("lo pedido: %v", pedidos)
	}
	if code, _, _ := correr(dir, "migracion", "ver", "acme/app", "ultima"); code != 0 || !strings.HasPrefix(pedidos[1], "GET /api/v1/projects/acme/app/migrations/latest") {
		t.Fatalf("la última: %v", pedidos)
	}
}

// Una migración fallida dice que el token va en la web, y una terminada, qué mirar antes de borrar el origen.
func TestMigracionDiceComoSeguir(t *testing.T) {
	for state, want := range map[string]string{"failed": "pulsa Reanudar", "done": "buscar \"github.com/acme/app\" --proyecto acme/app"} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			extra := ""
			if state == "done" {
				extra = `,"still_at_origin":{"total":0,"partial":false,"links":[]}`
			}
			_, _ = w.Write([]byte(`{"id":"00000000-0000-0000-0000-000000000001","source":"github.com/acme/app","state":"` + state + `","url":"https://hub.test/migraciones/1","pieces":[],"notes":[]` + extra + `}`))
		}))
		code, out, errs := correr(conSesion(t, srv.URL), "migracion", "ver", "acme/app", "ultima")
		srv.Close()
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("%s: %d %q %q", state, code, out, errs)
		}
	}
}

// Lo que no llegó se dice con su porqué: la pieza omitida, los avisos que no caben y la wiki que no viaja.
func TestMigracionDiceLoQueNoLlego(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"00000000-0000-0000-0000-000000000001","origin":"github","source":"github.com/acme/app","state":"done","url":"https://hub.test/migraciones/1",
			"pieces":[{"piece":"pulls","state":"skipped","detail":"Se omitio: el origen pide un token.","notes":60}],"notes":[{"piece":"pulls","ref":"#1","message":"sin enlazar"}]}`))
	}))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "migracion", "ver", "acme/app", "ultima")
	if code != 0 {
		t.Fatalf("%d %q %q", code, out, errs)
	}
	contiene(t, out, "el origen pide un token", "y 59 avisos", "pagina importar acme/app")
}

// Una dirección con la credencial dentro no sale de la máquina.
func TestMigrarNoMandaUnaDireccionConToken(t *testing.T) {
	var pedidos int
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { pedidos++ }))
	defer srv.Close()
	code, out, errs := correr(conSesion(t, srv.URL), "migrar", "acme/app", "github", "https://ana:valor-de-prueba@github.com/acme/app")
	if code != salidaUso || pedidos != 0 || strings.Contains(out+errs, "valor-de-prueba") {
		t.Fatalf("%d %d %q %q", code, pedidos, out, errs)
	}
}
