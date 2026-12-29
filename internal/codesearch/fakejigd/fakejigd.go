// Package fakejigd es un jigd de juguete para las pruebas de la búsqueda de código: sirve un proyecto con varios @N, cada uno con todos
// sus archivos, hablando el protocolo de P4 por un socket Unix (`tree` con `hash` y `last_tx`, `cat` con el contenido en línea,
// `log`, `show`, `folders`, `code_search`…). El hash de cada archivo sale de su contenido, como en jig: un archivo que no cambia entre dos @N
// conserva su hash.
package fakejigd

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jighub/internal/jigd"
)

// Version es el estado del tronco tras un @N: todos sus archivos.
type Version struct {
	Agent  string
	Motive string
	Task   string
	Files  map[string]string
}

// Repo es un proyecto de jig: Versions[0] es @1.
type Repo struct {
	Project  string
	Versions []Version
	// CatDelay hace lenta cada lectura de contenido en línea (para probar el avance de la indexación).
	CatDelay time.Duration
	// ListPage, si no es 0, hace de `jighubd`: contesta `tree_files` con ese número de archivos por página.
	ListPage int
	// Answer, si no es nil y dice ok, contesta en lugar del juguete (para probar fallos y respuestas recortadas).
	Answer func(op string, args map[string]any) (res any, err *jigd.Error, ok bool)
}

// Server es el jigd de juguete.
type Server struct {
	Client *jigd.Client
	repo   Repo
	calls  sync.Map // operación -> *atomic.Int64
	blobs  atomic.Int64
}

// Contents dice cuántos contenidos se pidieron por tandas (`trunk_blobs`).
func (s *Server) Contents() int { return int(s.blobs.Load()) }

// Hash es el hash que el juguete da a un contenido.
func Hash(content string) string {
	h := sha256.Sum256([]byte(content))
	return hex.EncodeToString(h[:16])
}

// Calls dice cuántas veces se llamó a una operación.
func (s *Server) Calls(op string) int {
	if v, ok := s.calls.Load(op); ok {
		return int(v.(*atomic.Int64).Load())
	}
	return 0
}

// Tip es el último @N.
func (s *Server) Tip() int { return len(s.repo.Versions) }

func num(v any) int {
	f, _ := v.(float64)
	return int(f)
}

// New arranca el servidor y devuelve el cliente que habla con él.
func New(t testing.TB, repo Repo) *Server {
	t.Helper()
	dir, err := os.MkdirTemp("", "fj")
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
	s := &Server{repo: repo}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, _ := bufio.NewReaderSize(conn, 1<<20).ReadBytes('\n')
				var req struct {
					ID   string
					Op   string
					Args map[string]any
				}
				_ = json.Unmarshal(line, &req)
				c, _ := s.calls.LoadOrStore(req.Op, new(atomic.Int64))
				c.(*atomic.Int64).Add(1)
				var res any
				var e *jigd.Error
				answered := false
				if s.repo.Answer != nil {
					res, e, answered = s.repo.Answer(req.Op, req.Args)
				}
				if !answered {
					res, e = s.handle(req.Op, req.Args)
				}
				resp := map[string]any{"id": req.ID}
				if e != nil {
					resp["ok"], resp["error"] = false, map[string]any{"code": e.Code, "message": e.Message}
				} else {
					resp["ok"], resp["result"] = true, res
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	s.Client = jigd.New(sock)
	return s
}

func (s *Server) files(tx int) map[string]string { return s.repo.Versions[tx-1].Files }

// lastTx es el último @N ≤ tx en que cambió el contenido de un archivo.
func (s *Server) lastTx(tx int, p string) int {
	last := 0
	for n := 1; n <= tx; n++ {
		c, ok := s.files(n)[p]
		if ok && (n == 1 || s.files(n - 1)[p] != c) {
			last = n
		}
	}
	return last
}

func (s *Server) rec(tx int) map[string]any {
	v := s.repo.Versions[tx-1]
	return map[string]any{"tx": tx, "parent": tx - 1, "agent": v.Agent, "kind": map[string]any{"type": "land"}, "files": 1, "folder": "f",
		"motive": v.Motive, "task": v.Task, "links": 0, "has_notes": false, "time_unix_ms": 1797865682778 + int64(tx)*60000}
}

func (s *Server) touched(tx int) []map[string]any {
	out := []map[string]any{}
	cur := s.files(tx)
	var prev map[string]string
	if tx > 1 {
		prev = s.files(tx - 1)
	}
	var names []string
	for p := range cur {
		names = append(names, p)
	}
	sort.Strings(names)
	for _, p := range names {
		old, had := prev[p]
		switch {
		case !had:
			out = append(out, map[string]any{"op": "add", "path": p, "size": len(cur[p])})
		case old != cur[p]:
			out = append(out, map[string]any{"op": "modify", "path": p, "size": len(cur[p])})
		}
	}
	for p := range prev {
		if _, ok := cur[p]; !ok {
			out = append(out, map[string]any{"op": "delete", "path": p, "size": 0})
		}
	}
	return out
}

func (s *Server) handle(op string, args map[string]any) (any, *jigd.Error) {
	tip := len(s.repo.Versions)
	tx := num(args["tx"])
	if tx == 0 {
		tx = tip
	}
	notFound := func(m string) (any, *jigd.Error) { return nil, &jigd.Error{Code: "NotFound", Message: m} }
	switch op {
	case "ping":
		return map[string]any{"ok": true}, nil
	case "projects":
		return map[string]any{"projects": []string{s.repo.Project}}, nil
	case "folders":
		return map[string]any{"project": s.repo.Project, "tip": tip, "folders": []any{},
			"trunk": map[string]any{"tip": tip, "green": tip, "green_full": tip, "green_scope": "full", "incident": nil, "unfull": 0, "unverified": 0, "verifying": false}}, nil
	case "verify_status":
		return map[string]any{"enabled": true, "mode": "manual", "tip": tip, "reverts": []any{}}, nil
	case "log":
		from, to, limit := num(args["from"]), num(args["to"]), num(args["limit"])
		out := []map[string]any{}
		for n := tip; n >= 1; n-- {
			if (to == 0 || n <= to) && n >= from && len(out) < limit {
				out = append(out, s.rec(n))
			}
		}
		return map[string]any{"project": s.repo.Project, "tip": tip, "records": out}, nil
	case "show":
		if tx < 1 || tx > tip {
			return notFound("no existe") // idioma: no
		}
		r := s.rec(tx)
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": r["agent"], "kind": r["kind"], "motive": r["motive"], "task": r["task"], "folder": "f",
			"time_unix_ms": r["time_unix_ms"], "files": len(s.touched(tx)), "links": map[string]any{"in": []any{}, "out": []any{}},
			"agent_says": map[string]any{"motive": r["motive"]}, "server_saw": map[string]any{"batch_size": 1}, "changes": s.touched(tx)}, nil
	case "markers": // sin marcadores: la búsqueda los mira cuando «en» no es un @N
		return map[string]any{"project": s.repo.Project, "tip": tip, "reserved": []any{}, "markers": []any{}, "deleted": []any{}}, nil
	case "git_index":
		return map[string]any{"project": s.repo.Project, "from": 1, "to": tip, "tip": tip, "exported_up_to": 0, "more": false, "entries": []any{}}, nil
	case "cat":
		if tx < 1 || tx > tip {
			return notFound("no existe ese @N") // idioma: no
		}
		p, _ := args["path"].(string)
		if p == "" || p == "." {
			return map[string]any{"tx": tx, "path": p, "kind": "dir"}, nil
		}
		content, ok := s.files(tx)[p]
		if !ok {
			return notFound("no existe " + p) // idioma: no
		}
		info := map[string]any{"tx": tx, "path": p, "kind": "file", "size": len(content), "hash": Hash(content), "mode": "0644"}
		if args["inline"] == true {
			if strings.IndexByte(content, 0) >= 0 || len(content) > 2<<20 {
				return nil, &jigd.Error{Code: "Unsupported", Message: "archivo binario o demasiado grande"} // idioma: no
			}
			if s.repo.CatDelay > 0 {
				time.Sleep(s.repo.CatDelay)
			}
			off, ln := num(args["offset"]), num(args["length"])
			off = min(off, len(content))
			end := min(off+ln, len(content))
			info["content"], info["encoding"], info["offset"], info["length"], info["eof"] = content[off:end], "utf8", off, end-off, end == len(content)
		}
		return info, nil
	case "trunk_blobs":
		if tx < 1 || tx > tip {
			return notFound("no existe ese @N") // idioma: no
		}
		byHash := map[string]string{}
		for _, c := range s.files(tx) {
			byHash[Hash(c)] = c
		}
		hashes, _ := args["hashes"].([]any)
		blobs := []any{}
		for _, h := range hashes {
			c, ok := byHash[fmt.Sprint(h)]
			if !ok {
				return notFound("ese contenido no es del árbol") // idioma: no
			}
			s.blobs.Add(1)
			time.Sleep(s.repo.CatDelay)
			blobs = append(blobs, map[string]any{"hash": h, "data": base64.StdEncoding.EncodeToString([]byte(c)), "next": nil})
		}
		return map[string]any{"blobs": blobs}, nil
	case "code_search":
		at := num(args["at"])
		if at < 1 || at > tip {
			return notFound("no existe ese @N") // idioma: no
		}
		return s.search(at, args)
	case "tree_files":
		if s.repo.ListPage == 0 {
			break
		}
		cursor, _ := args["cursor"].(string)
		var names []string
		for p := range s.files(tx) {
			if p > cursor {
				names = append(names, p)
			}
		}
		sort.Strings(names)
		var next any
		if len(names) > s.repo.ListPage {
			names = names[:s.repo.ListPage]
			next = names[len(names)-1]
		}
		files := [][]any{}
		for _, p := range names {
			content := s.files(tx)[p]
			files = append(files, []any{p, Hash(content), len(content), s.lastTx(tx, p)})
		}
		return map[string]any{"tx": tx, "files": files, "next": next}, nil
	case "tree":
		if tx < 1 || tx > tip {
			return notFound("no existe @N") // idioma: no
		}
		dir, _ := args["path"].(string)
		dir = strings.Trim(dir, "/")
		prefix := ""
		if dir != "" {
			prefix = dir + "/"
		}
		type dirInfo struct {
			files int
			size  int64
			last  int
		}
		dirs := map[string]*dirInfo{}
		var entries []map[string]any
		any_ := false
		var names []string
		for p := range s.files(tx) {
			names = append(names, p)
		}
		sort.Strings(names)
		for _, p := range names {
			if !strings.HasPrefix(p, prefix) {
				continue
			}
			any_ = true
			rest := p[len(prefix):]
			name, _, isDir := strings.Cut(rest, "/")
			content := s.files(tx)[p]
			last := s.lastTx(tx, p)
			if !isDir {
				entries = append(entries, map[string]any{"name": name, "path": p, "kind": "file", "size": len(content), "mode": "0644", "hash": Hash(content), "last_tx": last, "files": 0})
				continue
			}
			d := dirs[name]
			if d == nil {
				d = &dirInfo{}
				dirs[name] = d
			}
			d.files++
			d.size += int64(len(content))
			d.last = max(d.last, last)
		}
		if !any_ && dir != "" {
			return notFound("no existe " + dir) // idioma: no
		}
		// Como en jig, borrar algo dentro de una carpeta también cuenta como su último cambio.
		for n := 2; n <= tx; n++ {
			for p := range s.files(n - 1) {
				if _, ok := s.files(n)[p]; ok || !strings.HasPrefix(p, prefix) {
					continue
				}
				name, _, isDir := strings.Cut(p[len(prefix):], "/")
				if d := dirs[name]; isDir && d != nil {
					d.last = max(d.last, n)
				}
			}
		}
		for name, d := range dirs {
			entries = append(entries, map[string]any{"name": name, "path": path.Join(dir, name), "kind": "dir", "size": d.size, "mode": "0755", "hash": nil, "last_tx": d.last, "files": d.files})
		}
		return map[string]any{"project": s.repo.Project, "tx": tx, "path": dir, "entries": entries}, nil
	case "search":
		return map[string]any{"query": args["query"], "mode": "", "code": []any{}, "changes": []any{},
			"engine": map[string]any{"id": "hash-v1", "semantic": false, "note": ""}, "index": map[string]any{"state": "fresh", "rows": tip, "tip": tip}}, nil
	}
	return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op} // idioma: no
}
