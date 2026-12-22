package imgproxy

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

// Quien pide muchas imágenes que no contestan ocupa como mucho maxPerClient descargas: los demás y la caché siguen.
func TestProxyRepartePorQuienPide(t *testing.T) {
	var mu sync.Mutex
	running := 0
	hold := make(chan struct{})
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/lenta" {
			mu.Lock()
			running++
			mu.Unlock()
			<-hold
		}
		_, _ = w.Write(png)
	}))
	defer origin.Close()
	p := New([]byte("secreto"), true)
	from := func(addr, path string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, p.URL(origin.URL+path), nil)
		r.RemoteAddr = addr
		p.ServeHTTP(w, r)
		return w.Code
	}
	if code := from("[2001:db8::1]:1", "/en-cache"); code != 200 {
		t.Fatal(code)
	}

	var wg sync.WaitGroup
	for i := range 20 { // direcciones distintas de una misma /64
		wg.Add(1)
		go func() {
			defer wg.Done()
			from("[2001:db8::"+strconv.Itoa(i+1)+"]:1", "/lenta?n="+strconv.Itoa(i))
		}()
	}
	defer func() { close(hold); wg.Wait() }()
	count := func() int { mu.Lock(); defer mu.Unlock(); return running }
	for end := time.Now().Add(3 * time.Second); count() < maxPerClient && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if n := count(); n != maxPerClient {
		t.Fatalf("descargas a la vez de una /64: %d", n)
	}
	// Otras tres direcciones llenas no dejan fuera a quien no tiene nada dentro.
	for d := range 3 {
		for i := range 6 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				from("198.51.100."+strconv.Itoa(d+1)+":1", "/lenta?d="+strconv.Itoa(d)+"&n="+strconv.Itoa(i))
			}()
		}
	}
	full := maxParallel - maxParallel/4
	for end := time.Now().Add(3 * time.Second); count() < full && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond)
	if n := count(); n != full {
		t.Fatalf("cuatro direcciones ocupan %d descargas, tope %d", n, full)
	}
	done := make(chan [2]int, 1)
	go func() {
		done <- [2]int{from("192.0.2.7:1", "/otra"), from("[2001:db8::1]:1", "/en-cache")}
	}()
	select {
	case got := <-done:
		if got != [2]int{200, 200} {
			t.Fatalf("otro lector y la caché: %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("otro lector o la caché esperan detrás de quien llenó sus turnos")
	}
}
