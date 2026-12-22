package web

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func serve(h http.HandlerFunc, accept string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/x", nil)
	if accept != "" {
		req.Header.Set("Accept-Encoding", accept)
	}
	rec := httptest.NewRecorder()
	compress(h).ServeHTTP(rec, req)
	return rec
}

func TestCompressBigHTML(t *testing.T) {
	body := strings.Repeat("<li>hola mundo</li>\n", 500)
	rec := serve(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, body)
	}, "gzip, br")
	if rec.Header().Get("Content-Encoding") != "gzip" || rec.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("cabeceras: %v", rec.Header())
	}
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	if string(got) != body {
		t.Fatal("el cuerpo descomprimido no coincide")
	}
	if rec.Body.Len() > len(body)/5 {
		t.Fatalf("no comprimió: %d de %d", rec.Body.Len(), len(body))
	}
}

func TestCompressSkips(t *testing.T) {
	small := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<p>chico</p>")
	}
	if rec := serve(small, "gzip"); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "<p>chico</p>" {
		t.Fatalf("lo chico no se comprime: %v", rec.Header())
	}
	big := strings.Repeat("x", 5000)
	bin := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "image/png")
		_, _ = io.WriteString(w, big)
	}
	if rec := serve(bin, "gzip"); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != big {
		t.Fatal("una imagen no se comprime")
	}
	txt := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, big)
	}
	if rec := serve(txt, ""); rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != big {
		t.Fatal("sin Accept-Encoding no se comprime")
	}
	if rec := serve(txt, "gzip;q=0"); rec.Header().Get("Content-Encoding") != "" {
		t.Fatal("gzip;q=0 lo rechaza")
	}
	pre := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/css")
		w.Header().Set("Content-Encoding", "br")
		_, _ = io.WriteString(w, big)
	}
	if rec := serve(pre, "gzip"); rec.Header().Get("Content-Encoding") != "br" || rec.Body.String() != big {
		t.Fatal("lo ya codificado se deja")
	}
	sse := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, "data: 1\n\n")
		w.(http.Flusher).Flush()
	}
	rec := serve(sse, "gzip")
	if rec.Header().Get("Content-Encoding") != "" || rec.Body.String() != "data: 1\n\n" {
		t.Fatalf("SSE no se comprime: %v %q", rec.Header(), rec.Body.String())
	}
	nm := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNotModified) }
	if rec := serve(nm, "gzip"); rec.Code != 304 || rec.Header().Get("Content-Encoding") != "" {
		t.Fatal("304 sin cuerpo ni codificación")
	}
}

func TestCompressStreamedChunks(t *testing.T) {
	h := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for i := 0; i < 400; i++ {
			_, _ = io.WriteString(w, `{"clave":"valor repetido"},`)
		}
	}
	rec := serve(h, "gzip")
	zr, err := gzip.NewReader(rec.Body)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(zr)
	if len(got) != 400*len(`{"clave":"valor repetido"},`) {
		t.Fatalf("largo %d", len(got))
	}
}
