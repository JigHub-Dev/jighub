package web

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Dos cuentas piden todas las descargas que se les permiten y no las leen: una tercera descarga entera, compara y une, y a las
// dos primeras se les corta y sueltan puesto y memoria.
func TestDescargasSinLeerNoParanElServidor(t *testing.T) {
	stall, grace, total := tope.SendStall, tope.SendGrace, tope.Heavy.Total()
	tope.SendStall, tope.SendGrace = 5*time.Second, 5*time.Second
	tope.Heavy.SetTotal(350 << 20)
	t.Cleanup(func() {
		tope.SendStall, tope.SendGrace = stall, grace
		tope.Heavy.SetTotal(total)
	})

	cuentas := map[string]*store.User{}
	for _, n := range []string{"ana", "beto", "caro"} {
		cuentas[n] = &store.User{ID: uuid.New(), Kind: "person", Handle: n}
	}
	s := testServer(config.Config{})
	g := &descargasPuerta{maxTotal: 4}
	const trozos, trozo = 1024, 64 << 10 // 64 MiB: no cabe en los búferes de la conexión
	mux := http.NewServeMux()
	mux.HandleFunc("GET /descarga/{cuenta}", func(w http.ResponseWriter, r *http.Request) {
		cargo, quien, anonimo := cargoDescarga(r.Context(), cuentas[r.PathValue("cuenta")])
		if !g.entrarPersona(quien, anonimo) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		defer g.salirPersona(quien, anonimo)
		_, soltar, err := tope.Heavy.Reserve(cargo, downloadMemory)
		if err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		defer soltar()
		w.Header().Set("Content-Disposition", "attachment")
		b := make([]byte, trozo)
		for range trozos {
			if _, err := w.Write(b); err != nil {
				panic(http.ErrAbortHandler)
			}
		}
	})
	ts := httptest.NewServer(s.security(mux))
	defer ts.Close()

	var lentas []net.Conn
	defer func() {
		for _, c := range lentas {
			_ = c.Close()
		}
	}()
	pide := func(cuenta string) string { // pide y no lee más que el estado
		c, err := net.Dial("tcp", ts.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		lentas = append(lentas, c)
		if _, err := io.WriteString(c, "GET /descarga/"+cuenta+" HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		estado := make([]byte, len("HTTP/1.1 200"))
		if _, err := io.ReadFull(c, estado); err != nil {
			t.Fatal(err)
		}
		return string(estado[len(estado)-3:])
	}
	for _, cuenta := range []string{"ana", "beto"} {
		if got := pide(cuenta); got != "200" {
			t.Fatalf("la primera de %s: %s", cuenta, got)
		}
		if got := pide(cuenta); got != "429" {
			t.Fatalf("la segunda de %s: %s", cuenta, got)
		}
	}

	resp, err := http.Get(ts.URL + "/descarga/caro")
	if err != nil {
		t.Fatal(err)
	}
	n, err := io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK || n != trozos*trozo {
		t.Fatalf("la tercera descarga: %d, %d bytes, %v", resp.StatusCode, n, err)
	}
	g.mu.Lock()
	paradas := len(g.de)
	g.mu.Unlock()
	if paradas != 2 {
		t.Fatalf("las dos sin leer debían seguir abiertas: %d", paradas)
	}
	caro := authz.WithActor(context.Background(), func() authz.Actor { return actorOf(cuentas["caro"]) })
	for nombre, bytes := range map[string]int64{"comparar": compareMemory, "unir": 150 << 20} {
		_, soltar, err := tope.Heavy.TryReserve(caro, bytes)
		if err != nil {
			t.Fatalf("%s con las dos descargas paradas: %v", nombre, err)
		}
		soltar()
	}

	libre := func() bool {
		g.mu.Lock()
		defer g.mu.Unlock()
		return len(g.de) == 0
	}
	for fin := time.Now().Add(30 * time.Second); !libre(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(fin) {
			t.Fatal("las descargas sin leer siguen abiertas")
		}
	}
}
