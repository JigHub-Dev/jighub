package imgproxy

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

func TestFirmaCaducaHeadNoDescargaYTopePorDestino(t *testing.T) {
	hits := 0
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = w.Write(png)
	}))
	defer origin.Close()
	p := New([]byte("clave"), true)
	p.PerHostPerMinute = 2
	now := time.Now()
	p.now = func() time.Time { return now }

	first := p.URL(origin.URL + "/a.png")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest(http.MethodHead, first, nil))
	if w.Code != http.StatusOK || hits != 0 {
		t.Fatalf("HEAD sin caché: %d, %d descargas", w.Code, hits)
	}
	for i := range 2 {
		if w := get(p, p.URL(origin.URL+"/a.png?v="+strconv.Itoa(i))); w.Code != http.StatusOK {
			t.Fatalf("descarga %d: %d", i, w.Code)
		}
	}
	over := p.URL(origin.URL + "/a.png?v=9")
	w = get(p, over)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || hits != 2 {
		t.Fatalf("tope: %d %q, %d descargas", w.Code, w.Header().Get("Retry-After"), hits)
	}
	now = now.Add(time.Minute)
	if w := get(p, over); w.Code != http.StatusOK {
		t.Fatalf("al minuto siguiente: %d", w.Code)
	}
	now = now.Add((signedDays + 1) * 24 * time.Hour)
	if w := get(p, first); w.Code != http.StatusForbidden {
		t.Fatalf("una firma caducada no vale: %d", w.Code)
	}
}
