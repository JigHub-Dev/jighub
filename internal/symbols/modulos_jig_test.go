package symbols

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Abrir un archivo con muchas importaciones no cuesta una llamada a jig por cada una: se lista cada carpeta una vez.
func TestImportsListaCadaCarpetaUnaVez(t *testing.T) {
	dir, err := os.MkdirTemp("", "im")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	trees := map[string][]map[string]any{
		"":         {{"name": "go.mod", "kind": "file"}, {"name": "internal", "kind": "dir"}},
		"internal": {{"name": "a", "kind": "dir"}, {"name": "b", "kind": "dir"}, {"name": "atajo", "kind": "symlink"}},
	}
	var mu sync.Mutex
	calls := map[string]int{}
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
					ID   any            `json:"id"`
					Op   string         `json:"op"`
					Args map[string]any `json:"args"`
				}
				_ = json.Unmarshal(line, &req)
				at, _ := req.Args["path"].(string)
				mu.Lock()
				calls[req.Op]++
				mu.Unlock()
				resp := map[string]any{"id": req.ID, "ok": true}
				switch {
				case req.Op == "tree" && trees[at] != nil:
					resp["result"] = map[string]any{"tx": 1, "path": at, "entries": trees[at]}
				case req.Op == "cat" && at == "go.mod":
					resp["result"] = map[string]any{"tx": 1, "path": at, "kind": "file", "size": 9, "content": "module m\n", "encoding": "utf8", "offset": 0, "length": 9, "eof": true}
				default:
					resp["ok"], resp["error"] = false, map[string]any{"code": "NotFound", "message": "no existe " + at}
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()

	s := &Service{JD: jigd.New(sock)}
	src := "package main\n\nimport (\n\t\"m/internal/a\"\n\t\"m/internal/b\"\n\t\"m/internal/atajo\"\n\t\"m/internal/falta\"\n)\n"
	got, err := s.Imports(context.Background(), store.Project{JigdProject: "p"}, 1, "main.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, im := range got {
		paths = append(paths, im.Path)
	}
	if len(got) != 4 || got[0].Path != "internal/a" || got[1].Path != "internal/b" || got[2].Path != "" || got[3].Path != "" {
		t.Fatalf("destinos = %q", paths)
	}
	mu.Lock()
	defer mu.Unlock()
	if calls["tree"] != 2 {
		t.Errorf("llamadas a jig = %v, quería 2 listados", calls)
	}
}
