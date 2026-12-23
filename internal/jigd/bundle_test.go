package jigd_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"lukechampine.com/blake3"

	"jighub/internal/jigd"
)

// bundleServer contesta `git_bundle` en trozos de 7 bytes. `tweak` puede estropear cada respuesta; si devuelve un error de jig,
// se contesta ese.
type bundleServer struct {
	data  []byte
	calls int
	tweak func(call int, piece map[string]any) (code, message, reason string)
}

func (b *bundleServer) client(t *testing.T) *jigd.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID   string         `json:"id"`
			Args map[string]any `json:"args"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		b.calls++
		offset := 0
		if v, ok := req.Args["offset"].(float64); ok {
			offset = int(v)
		}
		base := 0
		if v, ok := req.Args["base"].(float64); ok {
			base = int(v)
		}
		chunk := b.data[offset:min(offset+7, len(b.data))]
		sum := blake3.Sum256(b.data)
		piece := map[string]any{"tip": 3, "base": base, "ref": "refs/heads/main", "head_commit": fmt.Sprintf("%040d", 3),
			"base_commit": nil, "size": len(b.data), "hash": hex.EncodeToString(sum[:]), "offset": offset, "length": len(chunk),
			"eof": offset+len(chunk) == len(b.data), "content_base64": base64.StdEncoding.EncodeToString(chunk)}
		if base > 0 {
			piece["base_commit"] = fmt.Sprintf("%040d", base)
		}
		if b.tweak != nil {
			if code, msg, reason := b.tweak(b.calls, piece); code != "" {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "ok": false,
					"error": map[string]any{"code": code, "message": msg, "details": map[string]any{"reason": reason}}})
				return
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": req.ID, "ok": true, "result": piece})
	}))
	t.Cleanup(srv.Close)
	c, err := jigd.NewNet(jigd.NetConfig{URL: srv.URL, Auth: &fakeAuth{}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestGitBundleEnTrozos(t *testing.T) {
	ctx := context.Background()
	data := []byte("un bundle de git que no cabe en un solo trozo")
	path := filepath.Join(t.TempDir(), "envio.bundle")

	b := &bundleServer{data: data}
	got, err := b.client(t).GitBundle(ctx, "demo", 1, path, 1<<20)
	if err != nil || got.Tip != 3 || got.Base != 1 || got.Size != int64(len(data)) || got.Head != fmt.Sprintf("%040d", 3) || got.BaseCommit != fmt.Sprintf("%040d", 1) {
		t.Fatalf("%+v, %v", got, err)
	}
	if read, err := os.ReadFile(path); err != nil || string(read) != string(data) || b.calls < 2 {
		t.Fatalf("%q, %d llamadas, %v", read, b.calls, err)
	}

	absent := func(why string) {
		t.Helper()
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s: quedó el archivo", why)
		}
	}
	for name, tweak := range map[string]func(int, map[string]any) (string, string, string){
		"hash": func(_ int, p map[string]any) (string, string, string) {
			p["hash"] = fmt.Sprintf("%064d", 1)
			return "", "", ""
		},
		"otra ref": func(_ int, p map[string]any) (string, string, string) {
			p["ref"] = "refs/heads/otra"
			return "", "", ""
		},
		"sin fin":      func(_ int, p map[string]any) (string, string, string) { p["content_base64"] = ""; return "", "", "" },
		"eof temprano": func(_ int, p map[string]any) (string, string, string) { p["eof"] = true; return "", "", "" },
		"cabeza rara": func(_ int, p map[string]any) (string, string, string) {
			p["head_commit"] = "--force"
			return "", "", ""
		},
	} {
		if _, err := (&bundleServer{data: data, tweak: tweak}).client(t).GitBundle(ctx, "demo", 0, path, 1<<20); !errors.Is(err, jigd.ErrBundle) {
			t.Errorf("%s: %v", name, err)
		}
		absent(name)
	}
	if _, err := (&bundleServer{data: data}).client(t).GitBundle(ctx, "demo", 0, path, 10); !errors.Is(err, jigd.ErrBundleTooLarge) {
		t.Errorf("tope: %v", err)
	}
	absent("tope")

	refused := &bundleServer{data: data, tweak: func(int, map[string]any) (string, string, string) {
		return "Forbidden", "la historia lleva rutas privadas", "private_paths"
	}}
	var e *jigd.Error
	if _, err := refused.client(t).GitBundle(ctx, "demo", 0, path, 1<<20); !errors.As(err, &e) || e.Code != "Forbidden" {
		t.Errorf("negativa: %v", err)
	}
	absent("negativa")

	// La descarga caducó a la mitad: se empieza otra vez, una sola.
	expired := &bundleServer{data: data, tweak: func(call int, _ map[string]any) (string, string, string) {
		if call == 2 {
			return "Conflict", "esa descarga ya no está en el servidor", "bundle_expired"
		}
		return "", "", ""
	}}
	if got, err := expired.client(t).GitBundle(ctx, "demo", 0, path, 1<<20); err != nil || got.Size != int64(len(data)) {
		t.Fatalf("tras caducar: %+v, %v", got, err)
	}
}

// Un jigd anterior no conoce la operación y el envío no se ofrece; uno que la conoce se queja de que falta el proyecto.
func TestAdmiteGitBundle(t *testing.T) {
	for message, want := range map[string]bool{"operación desconocida: git_bundle": false, "falta el argumento 'project'": true} {
		b := &bundleServer{data: []byte("x"), tweak: func(int, map[string]any) (string, string, string) { return "InvalidArgument", message, "" }}
		ok, err := b.client(t).AcceptsGitBundle(context.Background())
		if err != nil || ok != want {
			t.Errorf("%s: %v, %v", message, ok, err)
		}
	}
}
