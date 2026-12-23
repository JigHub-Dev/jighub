package web

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// El mismo número de @N en principal y en el tronco de una versión son árboles distintos: su CODEOWNERS no comparte caché.
func TestCodeownersPorTronco(t *testing.T) {
	dir, err := os.MkdirTemp("", "jo")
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
					ID   any
					Args struct{ Trunk string }
				}
				_ = json.Unmarshal(line, &req)
				content := "* @principal\n"
				if req.Args.Trunk != "" {
					content = "* @version\n"
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{
					"kind": "file", "size": len(content), "content": content, "encoding": "utf8", "offset": 0, "eof": true, "total": len(content), "tx": 5,
				}})
			}()
		}
	}()
	s := &Server{jd: jigd.New(sock), cache: newCache(10)}
	p := store.Project{JigdProject: "jig"}
	ctx := context.Background()
	for _, c := range []struct {
		ctx    context.Context
		quiere string
	}{{ctx, "principal"}, {jigd.WithTrunk(ctx, "v1"), "version"}, {ctx, "principal"}} {
		f := s.codeownersOf(c.ctx, p, 5)
		if f == nil {
			t.Fatal("sin CODEOWNERS")
		}
		if rule, ok := f.Match("a.go"); !ok || len(rule.Owners) != 1 || rule.Owners[0] != c.quiere {
			t.Errorf("responsables: %+v, quería %s", rule, c.quiere)
		}
	}
}
