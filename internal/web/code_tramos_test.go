package web

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"jighub/internal/web/vistas/vcodigo"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/store"
)

// tramosServer es un Server con un jigd de juguete cuya carpeta raíz tiene names. Con viejo, `tree` ignora limit y after y no
// responde total, como un jig anterior a los tramos. asked devuelve los limit pedidos.
func tramosServer(t *testing.T, names []string, viejo bool) (s *Server, asked func() []int) {
	t.Helper()
	slices.Sort(names) // el orden de jig: por bytes
	dir, err := os.MkdirTemp("", "jt")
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
	var mu sync.Mutex
	var limits []int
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
					Args struct {
						Project string
						Limit   int
						After   string
					}
				}
				_ = json.Unmarshal(line, &req)
				mu.Lock()
				if req.Args.Project != "" { // el saludo (`ping`) no es un tramo de carpeta
					limits = append(limits, req.Args.Limit)
				}
				mu.Unlock()
				page := names
				res := map[string]any{}
				if !viejo {
					from, found := slices.BinarySearch(names, req.Args.After)
					if found {
						from++
					}
					page = names[from:]
					res["total"], res["next"] = len(names), nil
					if req.Args.Limit > 0 && len(page) > req.Args.Limit {
						page = page[:req.Args.Limit]
						res["next"] = page[len(page)-1]
					}
				}
				entries := make([]map[string]any, len(page))
				for i, n := range page {
					entries[i] = map[string]any{"name": n, "path": n, "kind": "file"}
				}
				res["entries"] = entries
				_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": res})
			}()
		}
	}()
	return &Server{jd: jigd.New(sock), cache: newCache(100)}, func() []int {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(limits)
	}
}

func tramosNombres(n int) []string {
	names := []string{"readme.md"} // por bytes va detrás de todos los demás: no sale en el primer tramo
	for i := range n {
		names = append(names, fmt.Sprintf("f%05d", i))
	}
	return names
}

// Una carpeta grande se enseña igual con y sin tramos de jig: mismo total, mismo tramo y el README encontrado.
func TestFolderTramos(t *testing.T) {
	ctx, p := context.Background(), store.Project{JigdProject: "p"}
	for _, viejo := range []bool{false, true} {
		s, asked := tramosServer(t, tramosNombres(2500), viejo)
		head, err := s.folderHead(ctx, p, 3, "")
		if err != nil || head.Total != 2501 || head.Whole() != viejo {
			t.Fatalf("viejo=%v: total %d entera %v, %v", viejo, head.Total, head.Whole(), err)
		}
		from, to, pag := folderBounds(head.Total, "3", "/a")
		shown, err := s.folderSlice(ctx, p, 3, "", head, from, to)
		if err != nil || len(shown) != 501 || shown[0].Name != "f02000" || pag.Total != 2501 || pag.Next != "" {
			t.Fatalf("viejo=%v: tramo 3: %d entradas, %+v, %v", viejo, len(shown), pag, err)
		}
		name, err := s.folderReadme(ctx, p, 3, "", head)
		if err != nil || name != "readme.md" {
			t.Fatalf("viejo=%v: README %q, %v", viejo, name, err)
		}
		want := []int{folderPageSize, folderPageSize, 501, 32, 32, 32, 32}
		if viejo {
			want = []int{folderPageSize} // la carpeta entera llegó de una vez
		}
		if got := asked(); !slices.Equal(got, want) {
			t.Errorf("viejo=%v: tramos pedidos %v, quiero %v", viejo, got, want)
		}
	}
}

// Una lectura compartida sigue mientras alguien la espere (aunque se vaya quien la empezó), se cancela cuando se va la última y
// una petición nueva no se engancha a la cancelada.
func TestTreeSharedCancel(t *testing.T) {
	c := newCache(10)
	waiters := func(key string, n int) {
		for {
			c.tree.mu.Lock()
			f := c.tree.m[key+"#0"]
			ok := f != nil && f.waiters == n
			c.tree.mu.Unlock()
			if ok {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	release := make(chan struct{})
	loads := make(chan context.Context, 4)
	load := func(ctx context.Context) (int, error) {
		loads <- ctx
		select {
		case <-release:
			return 7, nil
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
	ask := func(key string) (context.CancelFunc, <-chan error) {
		ctx, cancel := context.WithCancel(context.Background())
		res := make(chan error, 1)
		go func() {
			v, err := treeShared(ctx, c, key, load)
			if err == nil && v != 7 {
				err = fmt.Errorf("valor %d", v)
			}
			res <- err
		}()
		return cancel, res
	}

	// Se van las dos: la carga se cancela y la siguiente empieza otra.
	cancel1, res1 := ask("a")
	first := <-loads
	cancel2, res2 := ask("a")
	waiters("a", 2)
	cancel2()
	if err := <-res2; !errors.Is(err, context.Canceled) {
		t.Fatalf("la segunda: %v", err)
	}
	if first.Err() != nil {
		t.Fatal("se canceló con alguien esperando")
	}
	cancel1()
	if err := <-res1; !errors.Is(err, context.Canceled) {
		t.Fatalf("la primera: %v", err)
	}
	_, res3 := ask("a")
	<-loads

	// Se va quien la empezó: la otra recibe el dato.
	cancel4, res4 := ask("b")
	shared := <-loads
	_, res5 := ask("b")
	waiters("b", 2)
	cancel4()
	waiters("b", 1)
	if shared.Err() != nil {
		t.Fatal("se canceló con alguien esperando")
	}

	close(release)
	for _, res := range []<-chan error{res3, res4, res5} {
		if err := <-res; err != nil {
			t.Error(err)
		}
	}
}

// Una carpeta que cabe en un tramo queda entera para quien la necesite así, sin volver a jig.
func TestFolderHeadWhole(t *testing.T) {
	ctx, p := context.Background(), store.Project{JigdProject: "p"}
	s, asked := tramosServer(t, tramosNombres(3), false)
	if head, err := s.folderHead(ctx, p, 3, ""); err != nil || !head.Whole() || len(head.Entries) != 4 {
		t.Fatalf("%+v %v", head, err)
	}
	if es, err := s.treeMemo(ctx, p, 3, ""); err != nil || len(es) != 4 || len(asked()) != 1 {
		t.Errorf("%d entradas, %d llamadas, %v", len(es), len(asked()), err)
	}
}

// jigTrabado contesta a todo `tree` con res. Tras veinte llamadas deja de dar cursor, para que un bucle sin salida acabe.
func jigTrabado(t *testing.T, res map[string]any) (jd *jigd.Client, calls func() int) {
	t.Helper()
	dir, err := os.MkdirTemp("", "jt")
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
	var mu sync.Mutex
	n := 0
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
					ID any
					Op string
				}
				_ = json.Unmarshal(line, &req)
				out := map[string]any{}
				if req.Op == "tree" {
					mu.Lock()
					n++
					out = res
					if n > 20 {
						out = map[string]any{"entries": []any{}, "next": nil}
					}
					mu.Unlock()
				}
				_ = json.NewEncoder(conn).Encode(map[string]any{"id": req.ID, "ok": true, "result": out})
			}()
		}
	}()
	return jigd.New(sock), func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

// Un jig que no avanza (cursor sin entradas o el mismo cursor) corta la lectura a la primera y no se da la carpeta por entera.
func TestFolderSliceSinAvance(t *testing.T) {
	entry := map[string]any{"name": "a", "path": "a", "kind": "file"}
	for name, res := range map[string]map[string]any{
		"sin entradas": {"entries": []any{}, "next": "n", "total": 3000},
		"repetido":     {"entries": []any{entry}, "next": "m", "total": 3000},
	} {
		jd, calls := jigTrabado(t, res)
		s := &Server{jd: jd, cache: newCache(100)}
		head := Listing{Entries: make([]vcodigo.Entry, folderPageSize), Total: 3 * folderPageSize, Next: "m"}
		shown, err := s.folderSlice(context.Background(), store.Project{JigdProject: "p"}, 3, "", head, 2*folderPageSize, 2*folderPageSize+10)
		if !errors.Is(err, errCarpetaIncompleta) || len(shown) != 0 || calls() != 1 {
			t.Errorf("%s: %d entradas, %d llamadas, %v", name, len(shown), calls(), err)
		}
	}
}
