package web

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"jighub/internal/jigd"
)

// Si jig falla a mitad de un archivo, la respuesta comprimida se corta: nunca pasa por el archivo entero.
func TestCrudoConGzipSeCortaSiFallaElSegundoTrozo(t *testing.T) {
	first := strings.Repeat("abcdefg\n", jigd.StreamChunk/8)
	dir, err := os.MkdirTemp("", "jh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID   json.RawMessage
					Args struct{ Offset int }
				}
				_ = json.Unmarshal(line, &req)
				resp := map[string]any{"id": req.ID, "ok": false, "error": map[string]any{"code": "Internal", "message": "roto"}}
				if req.Args.Offset == 0 {
					resp = map[string]any{"id": req.ID, "ok": true, "result": map[string]any{"tx": 1, "path": "big.txt", "kind": "file",
						"size": 2 * jigd.StreamChunk, "hash": "h", "content": first, "encoding": "utf8", "offset": 0, "length": len(first), "eof": false}}
				}
				b, _ := json.Marshal(resp)
				_, _ = conn.Write(append(b, '\n'))
			}()
		}
	}()
	c := jigd.New(sock)
	srv := httptest.NewServer(compress(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f, _, err := c.OpenContent(r.Context(), "jig", 1, "big.txt")
		if err != nil {
			t.Error(err)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		serveRaw(w, r, "big.txt", f)
	})))
	defer srv.Close()

	req, err := http.NewRequest(http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept-Encoding", "gzip") // puesta a mano, el cliente no descomprime solo
	resp, err := srv.Client().Do(req)
	if err != nil {
		return // cortada antes de que saliera nada
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err == nil {
		t.Errorf("la conexión tenía que cortarse: %d bytes", len(raw))
	}
	if zr, err := gzip.NewReader(bytes.NewReader(raw)); err == nil {
		if _, err := io.ReadAll(zr); err == nil {
			t.Error("el gzip de una respuesta cortada no puede cerrar como válido")
		}
	}
}
