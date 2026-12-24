package averia_test

import (
	"bufio"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/averia"
	"jighub/internal/jigd"
)

// Un 500 de la API porque jigd se cortó o no contesta dice qué pasó y si pudo quedar hecho, no «No se pudo completar».
func TestUn500PorJigdCortadoDiceQuePaso(t *testing.T) {
	dir, err := os.MkdirTemp("", "jh")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() { // lee la petición y cuelga sin contestar
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_, _ = bufio.NewReader(conn).ReadBytes('\n')
			conn.Close()
		}
	}()
	cut, gone := jigd.New(sock), jigd.New(filepath.Join(dir, "no-hay.sock"))
	cut.WaitFor(0)
	gone.WaitFor(0)

	for name, c := range map[string]struct {
		call    func(r *http.Request)
		sent    int // con qué estado contestaba la ruta
		status  int
		code    string
		applied string
	}{
		"escritura sin respuesta":         {func(r *http.Request) { _ = cut.RemoveFreeze(r.Context(), "p", 1) }, 502, 502, "unknown_outcome", averia.Quiza},
		"jigd apagado":                    {func(r *http.Request) { _ = gone.RemoveFreeze(r.Context(), "p", 1) }, 500, 503, "unavailable", averia.No},
		"jigd apagado, con código propio": {func(r *http.Request) { _ = gone.RemoveFreeze(r.Context(), "p", 1) }, 503, 503, "server_error_propio", averia.No},
		"fallo de otra cosa":              {func(*http.Request) {}, 500, 500, "server_error", averia.Quiza},
	} {
		h := averia.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c.call(r)
			w.WriteHeader(c.sent)
			code := "server_error"
			if c.code == "server_error_propio" {
				code = c.code
			}
			_, _ = w.Write([]byte(`{"error":{"code":"` + code + `","message":"No se pudo completar la operación."}}`))
		}))
		r := httptest.NewRequest("POST", "/api/v1/x", nil)
		ctx, _ := jigd.WithTiming(r.Context())
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r.WithContext(ctx))
		var env struct {
			Error struct{ Code, Message, Applied string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatal(err)
		}
		if w.Code != c.status || env.Error.Code != c.code || env.Error.Message == "" || env.Error.Applied != c.applied {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}
