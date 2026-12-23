package web_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// Un audio o un vídeo se ve con el reproductor del navegador, por tramos, y el crudo sale con su tipo, aislado y sin adivinar.
func TestVisorMedios(t *testing.T) {
	mp4 := append([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00"), []byte("0123456789")...)
	wav := []byte("RIFF\x24\x00\x00\x00WAVEfmt \x10\x00\x00\x00")
	e := newVisoresEnv(t, map[string][]byte{
		"demo.mp4":    mp4,
		"aviso.wav":   wav,
		"puntero.mp4": []byte("version https://git-lfs.github.com/spec/v1\nsize 12\n"),
		"falso.mp3":   []byte("<html><script>alert(1)</script></html>"),
	})

	b := body(e.get(t, "/equipo/jig/archivo/demo.mp4"))
	mustContain(t, "vídeo", b, `<video controls preload="metadata"`, `src="/equipo/jig/crudo/@1/demo.mp4"`, "Vídeo · MP4")
	mustNotContain(t, "vídeo", b, "autoplay", "Archivo binario")
	b = body(e.get(t, "/equipo/jig/archivo/aviso.wav"))
	mustContain(t, "audio", b, `<audio controls preload="metadata"`, "Audio · WAV")

	// lo que se llama como un medio y es texto se lee como texto
	for _, name := range []string{"puntero.mp4", "falso.mp3"} {
		b = body(e.get(t, "/equipo/jig/archivo/"+name))
		mustContain(t, name, b, `id="L1"`)
		mustNotContain(t, name, b, "<video", "<audio", "<script>alert")
	}

	w := e.get(t, "/equipo/jig/crudo/@1/falso.mp3")
	if h := w.Header(); h.Get("Content-Type") != "audio/mpeg" || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Security-Policy") != "default-src 'none'; sandbox" {
		t.Errorf("cabeceras del crudo: %v", w.Header())
	}

	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/crudo/@1/demo.mp4", nil)
	r.AddCookie(e.cookie)
	r.Header.Set("Range", "bytes=4-7")
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "ftyp" || rec.Header().Get("Content-Type") != "video/mp4" {
		t.Errorf("tramo: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
}
