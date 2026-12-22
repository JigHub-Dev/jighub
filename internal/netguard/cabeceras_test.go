package netguard_test

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"

	"jighub/internal/netguard"
)

// hugeHeaders contesta a cada conexión con 1 MiB de cabeceras. La respuesta está armada de antemano: lo que se mida de
// memoria es del cliente.
func hugeHeaders(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	b.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 0\r\n")
	for i := 0; b.Len() < 1<<20; i++ {
		fmt.Fprintf(&b, "X-Pad-%d: %s\r\n", i, strings.Repeat("a", 1000))
	}
	b.WriteString("\r\n")
	raw := []byte(b.String())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if _, err := http.ReadRequest(bufio.NewReader(c)); err == nil {
					_, _ = c.Write(raw)
				}
			}()
		}
	}()
	return "http://" + ln.Addr().String()
}

func TestHugeResponseHeadersAreRejected(t *testing.T) {
	url := hugeHeaders(t)
	c := netguard.NewClient(netguard.Options{AllowPrivate: true})
	resp, err := c.Get(url)
	if err == nil {
		resp.Body.Close()
		t.Fatal("aceptó 1 MiB de cabeceras")
	}
	if !strings.Contains(err.Error(), "exceeded") {
		t.Fatalf("falló por otra cosa: %v", err)
	}
}

// 16 a la vez: cada una lee como mucho el tope, no lo que mande el otro lado. Sin tope son más de 2 MiB por petición.
func TestHugeResponseHeadersDoNotExhaustMemory(t *testing.T) {
	url := hugeHeaders(t)
	c := netguard.NewClient(netguard.Options{AllowPrivate: true})
	const n = 16
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	var wg sync.WaitGroup
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if resp, err := c.Get(url); err == nil {
				resp.Body.Close()
				t.Error("aceptó 1 MiB de cabeceras")
			}
		}()
	}
	wg.Wait()
	runtime.ReadMemStats(&after)
	got := after.TotalAlloc - before.TotalAlloc
	t.Logf("%d respuestas de 1 MiB de cabeceras: %d KiB reservados en total", n, got>>10)
	if got > n*512<<10 {
		t.Fatalf("reservó %d KiB", got>>10)
	}
}

// Por HTTP/2 el tope es el mismo.
func TestHugeResponseHeadersAreRejectedOverHTTP2(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/grande" {
			for i := range 1024 {
				w.Header().Set(fmt.Sprintf("X-Pad-%d", i), strings.Repeat("a", 1000))
			}
		}
		_, _ = io.WriteString(w, "hola")
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	tr := netguard.Transport(true)
	tr.TLSClientConfig = srv.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	c := &http.Client{Transport: tr}
	resp, err := c.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.ProtoMajor != 2 {
		t.Fatalf("no es HTTP/2: %s", resp.Proto)
	}
	if resp, err := c.Get(srv.URL + "/grande"); err == nil {
		resp.Body.Close()
		t.Fatal("aceptó 1 MiB de cabeceras por HTTP/2")
	}
	if tr.ResponseHeaderTimeout == 0 {
		t.Error("sin plazo para las cabeceras")
	}
}
