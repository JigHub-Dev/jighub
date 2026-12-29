package web_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// cadena es un tronco del jigd de juguete: lo que cada @N escribió y quién.
type cadena struct {
	tip      int
	versions map[int]map[string]string
	agents   map[int]string
	motives  map[int]string
	touched  map[int][]string
	attr     map[string]map[int][]int // ruta -> @N -> el @N que escribió cada línea
	green    int
}

func (c *cadena) rec(tx int) map[string]any {
	kind := "land"
	if tx == 1 && c.agents[1] == "ana" && c.green == 2 {
		kind = "origin"
	}
	return map[string]any{"tx": tx, "parent": tx - 1, "agent": c.agents[tx], "kind": map[string]any{"type": kind}, "files": len(c.touched[tx]), "folder": "f",
		"motive": c.motives[tx], "task": "tarea " + strconv.Itoa(tx), "links": 0, "has_notes": false, "time_unix_ms": 1797865682778 + int64(tx)*60000}
}

// entries lista una carpeta de @tx como lo haría `tree`: carpetas con `files` y `last_tx`, archivos con su último @N.
func (c *cadena) entries(tx int, dir string) ([]map[string]any, bool) {
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	names := map[string]bool{}
	for p := range c.versions[tx] {
		if strings.HasPrefix(p, prefix) {
			first, rest, _ := strings.Cut(strings.TrimPrefix(p, prefix), "/")
			names[first] = rest != ""
		}
	}
	if len(names) == 0 {
		return nil, false
	}
	keys := make([]string, 0, len(names))
	for k := range names {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := []map[string]any{}
	for _, name := range keys {
		isDir := names[name]
		full := prefix + name
		last, files, size := 0, 0, 0
		for p, content := range c.versions[tx] {
			if p == full || (isDir && strings.HasPrefix(p, full+"/")) {
				files++
				size += len(content)
			}
		}
		for n := 1; n <= tx; n++ {
			for _, p := range c.touched[n] {
				if p == full || (isDir && strings.HasPrefix(p, full+"/")) {
					last = n
				}
			}
		}
		e := map[string]any{"name": name, "path": full, "kind": "file", "size": size, "mode": "0644", "hash": fakejigd.Hash(c.versions[tx][full]), "last_tx": last, "files": 0}
		if isDir {
			e["kind"], e["hash"], e["files"] = "dir", nil, files
		}
		out = append(out, e)
	}
	return out, true
}

// changes son los archivos que tocó @tx, como los da `show` (el índice de rutas de jighub los lee de ahí).
func (c *cadena) changes(tx int) []map[string]any {
	out := []map[string]any{}
	for _, p := range c.touched[tx] {
		op := "modify"
		if _, before := c.versions[tx-1][p]; tx == 1 || !before {
			op = "add"
		}
		out = append(out, map[string]any{"op": op, "path": p, "size": len(c.versions[tx][p])})
	}
	return out
}

func (c *cadena) touches(tx int, path string) bool {
	for _, p := range c.touched[tx] {
		if p == path {
			return true
		}
	}
	return false
}

// trunkJigd es un jigd de juguete con dos troncos del proyecto `jig`: `principal` (@1 a @3, como codeJigd) y `v1`, que nació de
// principal@1 y tiene su propio @2 y @3 con contenido distinto. Entiende `trunk` en las lecturas y `trunks`.
//
//	v1@1 ana   origen (el árbol de principal@1)
//	v1@2 maria arregla A en v1: a.go cambia y nace docs/guia.md
//	v1@3 maria añade notas: a.go cambia y nace notas.txt
func trunkJigd(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jt")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	readme := "# Hola\n\nVer [a](a.go).\n"
	principal := &cadena{
		tip: 3, green: 3,
		versions: map[int]map[string]string{
			1: {"a.go": "package a\n\nfunc A() {}\n", "README.md": readme},
			2: {"a.go": "package a\n\nfunc A() {}\nfunc B() {}\n", "README.md": readme},
			3: {"a.go": "package a\n\nfunc A() { x() }\nfunc B() {}\n", "README.md": readme},
		},
		agents:  map[int]string{1: "ana", 2: "ana", 3: "luis"},
		motives: map[int]string{1: "crea el paquete", 2: "añade B", 3: "A llama a x"},
		touched: map[int][]string{1: {"a.go", "README.md"}, 2: {"a.go"}, 3: {"a.go"}},
		attr:    map[string]map[int][]int{"a.go": {1: {1, 1, 1}, 2: {1, 1, 1, 2}, 3: {1, 1, 3, 2}}},
	}
	v1 := &cadena{
		tip: 3, green: 2,
		versions: map[int]map[string]string{
			1: {"a.go": "package a\n\nfunc A() {}\n", "README.md": readme},
			2: {"a.go": "package a\n\nfunc A() { v1() }\n", "README.md": readme, "docs/guia.md": "# Guía de v1\n"},
			3: {"a.go": "package a\n\nfunc A() { v1() }\n// solo v1\n", "README.md": readme, "docs/guia.md": "# Guía de v1\n", "notas.txt": "solo v1\n"},
		},
		agents:  map[int]string{1: "ana", 2: "maria", 3: "maria"},
		motives: map[int]string{1: "nace de principal@1", 2: "arregla A en v1", 3: "añade notas"},
		touched: map[int][]string{1: {"a.go", "README.md"}, 2: {"a.go", "docs/guia.md"}, 3: {"a.go", "notas.txt"}},
		attr:    map[string]map[int][]int{"a.go": {1: {1, 1, 1}, 2: {1, 1, 2}, 3: {1, 1, 2, 3}}},
	}
	chainOf := func(args map[string]any) (*cadena, bool) {
		switch tr, _ := args["trunk"].(string); tr {
		case "", "principal":
			return principal, true
		case "v1":
			return v1, true
		}
		return nil, false
	}
	hashOf := func(c *cadena, tx int, path string) string {
		if c == v1 {
			return "v1h" + strconv.Itoa(tx) + path
		}
		return "h" + strconv.Itoa(tx) + path
	}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		if op == "ping" {
			return map[string]any{"ok": true}, nil
		}
		if op == "projects" {
			return map[string]any{"projects": []string{"jig"}}, nil
		}
		// comparar pregunta por un marcador cuando un punto no es un número: aquí no hay ninguno.
		if op == "markers" {
			return map[string]any{"project": "jig", "tip": 3, "reserved": []any{}, "markers": []any{}, "deleted": []any{}}, nil
		}
		if op == "trunks" {
			return map[string]any{"project": "jig", "open": 1, "max": 8, "trunks": []any{
				map[string]any{"name": "principal", "state": "abierto", "purpose": "", "origin": nil, "tip": 3, "green": 3, "green_full": 3, "incident": nil},
				map[string]any{"name": "v1", "state": "abierto", "purpose": "mantenimiento de la versión 1", "origin": map[string]any{"trunk": "principal", "tx": 1},
					"tip": 3, "green": 2, "green_full": nil, "incident": nil, "created_by": "ana", "created_ms": 1797865682778,
					"idle_close_ms": nil, "closes_at_ms": nil, "grafted_changes": []any{},
					"pending_graft": map[string]any{"to": "principal", "ranges": []any{map[string]any{"from": 2, "to": 3}}, "count": 2}},
			}}, nil
		}
		c, ok := chainOf(args)
		if !ok {
			return nil, &jigd.Error{Code: "NotFound", Message: "no existe ese tronco"}
		}
		tx := int(num(args["tx"]))
		if tx == 0 {
			tx = c.tip
		}
		if op == "code_search" {
			at, query := int(num(args["at"])), args["query"].(string)
			files := []any{}
			for _, path := range slices.Sorted(maps.Keys(c.versions[at])) {
				for n, line := range strings.Split(c.versions[at][path], "\n") {
					if a := strings.Index(line, query); a >= 0 {
						files = append(files, map[string]any{"path": path, "more": false,
							"lines": []any{map[string]any{"n": n + 1, "text": line, "spans": [][2]int{{a, a + len(query)}}, "matches": 1}}})
						break
					}
				}
			}
			return map[string]any{"state": "ready", "indexed": true, "at": at, "files": files}, nil
		}
		switch op {
		case "folders":
			return map[string]any{"project": "jig", "tip": c.tip, "folders": []any{},
				"trunk": map[string]any{"tip": c.tip, "green": c.green, "green_full": c.green, "green_scope": "full", "incident": nil, "unfull": 0, "unverified": c.tip - c.green, "verifying": false}}, nil
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": c.tip, "reverts": []any{}}, nil
		case "log":
			from, to, limit := int(num(args["from"])), int(num(args["to"])), int(num(args["limit"]))
			path, _ := args["path"].(string)
			if limit == 0 {
				limit = 20
			}
			out := []map[string]any{}
			for n := c.tip; n >= 1; n-- {
				if (to == 0 || n <= to) && n >= from && len(out) < limit && (path == "" || c.touches(n, path)) {
					out = append(out, c.rec(n))
				}
			}
			return map[string]any{"project": "jig", "tip": c.tip, "records": out, "more": false, "next_before": nil}, nil
		case "show":
			if tx < 1 || tx > c.tip {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
			}
			r := c.rec(tx)
			return map[string]any{"tx": tx, "parent": tx - 1, "agent": r["agent"], "kind": r["kind"], "motive": r["motive"], "task": r["task"], "folder": "f",
				"time_unix_ms": r["time_unix_ms"], "files": len(c.touched[tx]), "links": map[string]any{"in": []any{}, "out": []any{}},
				"agent_says": map[string]any{"motive": r["motive"]}, "server_saw": map[string]any{"batch_size": 1}, "changes": c.changes(tx)}, nil
		case "cat":
			path, _ := args["path"].(string)
			if path == "" || path == "." {
				return map[string]any{"tx": tx, "path": path, "kind": "dir"}, nil
			}
			content, ok := c.versions[tx][path]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + path} // como jig: tampoco responde sobre una carpeta
			}
			info := map[string]any{"tx": tx, "path": path, "kind": "file", "size": len(content), "hash": hashOf(c, tx, path), "mode": "0644"}
			if args["inline"] == true {
				off, ln := int(num(args["offset"])), int(num(args["length"]))
				off = min(off, len(content))
				end := min(off+ln, len(content))
				info["content"], info["encoding"], info["offset"], info["length"], info["eof"] = content[off:end], "utf8", off, end-off, end == len(content)
			}
			return info, nil
		case "trunk_blobs": // por huella, la de `tree`, y del tronco que se pida
			byHash := map[string]string{}
			for _, content := range c.versions[tx] {
				byHash[fakejigd.Hash(content)] = content
			}
			hashes, _ := args["hashes"].([]any)
			blobs := []any{}
			for _, h := range hashes {
				content, ok := byHash[h.(string)]
				if !ok {
					return nil, &jigd.Error{Code: "NotFound", Message: "ese contenido no es del árbol"}
				}
				blobs = append(blobs, map[string]any{"hash": h, "data": base64.StdEncoding.EncodeToString([]byte(content)), "next": nil})
			}
			return map[string]any{"blobs": blobs}, nil
		case "tree":
			p, _ := args["path"].(string)
			entries, ok := c.entries(tx, p)
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			return map[string]any{"project": "jig", "tx": tx, "path": p, "entries": entries}, nil
		case "blame":
			path, _ := args["path"].(string)
			if args["follow_renames"] != true {
				return nil, &jigd.Error{Code: "InvalidArgument", Message: "falta follow_renames"}
			}
			lineTx, ok := c.attr[path][tx]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + path}
			}
			ranges := []map[string]any{}
			for from := 0; from < len(lineTx); {
				to := from
				for to+1 < len(lineTx) && lineTx[to+1] == lineTx[from] {
					to++
				}
				n := lineTx[from]
				ranges = append(ranges, map[string]any{"from": from + 1, "to": to + 1, "tx": n, "agent": c.agents[n], "motive": c.motives[n], "task": "t", "time_unix_ms": 1797865682778 + int64(n)*60000})
				from = to + 1
			}
			return map[string]any{"project": "jig", "path": path, "tx": tx, "content_hash": "x", "lines": len(lineTx), "ranges": ranges, "truncated": false, "follow_renames": true, "renamed_from": []string{}}, nil
		case "git_index":
			return map[string]any{"project": "jig", "from": 1, "to": 3, "tip": 3, "exported_up_to": 0, "more": false, "entries": []any{}}, nil
		case "diff":
			text := "--- a/a.go\n+++ b/a.go\n@@ -3 +3 @@\n-func A() {}\n+func A() { x() }\n"
			if c == v1 {
				text = "--- a/a.go\n+++ b/a.go\n@@ -3 +3 @@\n-func A() {}\n+func A() { v1() }\n"
			}
			return map[string]any{"label": map[string]any{"kind": "range", "tx": c.tip, "motive": "m"}, "matching": 1, "shown": 1, "next": nil, "added": 1, "removed": 1, "files": []any{
				map[string]any{"path": "a.go", "op": "modify", "added": 1, "removed": 1, "diff": text}}}, nil
		}
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
	}
	// jig acepta un rango entre troncos en `diff`: aquí, lo que solo tiene v1.
	crossed := func(op string, args map[string]any) (any, *jigd.Error) {
		if spec, _ := args["tx"].(string); op != "diff" || spec != "principal@3..v1@3" {
			return handler(op, args)
		}
		return map[string]any{"label": map[string]any{"kind": "range", "tx": 3, "motive": "m"}, "matching": 1, "shown": 1, "next": nil, "added": 1, "removed": 0, "files": []any{
			map[string]any{"path": "notas.txt", "op": "add", "added": 1, "removed": 0, "diff": "--- /dev/null\n+++ b/notas.txt\n@@ -0,0 +1 @@\n+solo v1\n"}}}, nil
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				var req struct {
					ID   string
					Op   string
					Args map[string]any
				}
				_ = json.Unmarshal(line, &req)
				res, e := crossed(req.Op, req.Args)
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
	return jigd.New(sock)
}

func newTrunkEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, trunkJigd(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{h: srv.Handler(), service: svc, q: q}
	e.login(t)
	return e
}

func TestTroncoExploradorLeeElTroncoElegido(t *testing.T) {
	e := newTrunkEnv(t)
	w := e.get(t, "/equipo/jig/arbol/v1@tip")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("árbol de v1: %d %s", w.Code, b[:min(len(b), 300)])
	}
	// lo que es del tronco: carpeta y archivos, con sus enlaces en el mismo tronco
	mustContain(t, "árbol de v1", b, "Miras el tronco", "mantenimiento de la versión 1", "docs", "notas.txt",
		`href="/equipo/jig/archivo/v1@tip/a.go"`, `href="/equipo/jig/arbol/v1@tip/docs"`)
	if strings.Contains(b, "/equipo/jig/cambio/") {
		t.Error("en otro tronco ningún cambio puede apuntar a /cambio/N (sería el @N de principal)")
	}
	if strings.Contains(b, "luis") || strings.Contains(b, "A llama a x") {
		t.Error("el árbol de v1 no puede nombrar cambios de principal")
	}
	// los enlaces relativos del README siguen en el tronco y en su @N
	mustContain(t, "README de v1", b, `href="/equipo/jig/archivo/v1@3/a.go"`)

	// en un @N fijo del tronco
	b = body(e.get(t, "/equipo/jig/arbol/v1@2"))
	mustContain(t, "árbol en v1@2", b, `/equipo/jig/arbol/v1@2/docs`)
	if strings.Contains(b, "notas.txt") {
		t.Error("notas.txt nace en v1@3")
	}
	if w := e.get(t, "/equipo/jig/arbol/v1@99"); w.Code != http.StatusNotFound {
		t.Errorf("v1@99 debe dar 404, dio %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/arbol/v1@tip/docs"); w.Code != 200 || !strings.Contains(body(w), "guia.md") {
		t.Errorf("carpeta de v1: %d", w.Code)
	}
}

func TestTroncoNoMezclaMemoriaConPrincipal(t *testing.T) {
	e := newTrunkEnv(t)
	// primero principal, después el tronco: el mismo @N, otro contenido
	pa := body(e.get(t, "/equipo/jig/archivo/@2/a.go"))
	ta := body(e.get(t, "/equipo/jig/archivo/v1@2/a.go"))
	mustContain(t, "principal @2", pa, "añade B")
	if strings.Contains(pa, "A llama a x") || strings.Contains(pa, "arregla A en v1") {
		t.Error("principal@2 no tiene ni lo de @3 ni lo de v1")
	}
	if strings.Contains(ta, "añade B") || strings.Contains(ta, "luis") {
		t.Error("v1@2 no es principal@2")
	}
	mustContain(t, "v1@2", ta, "arregla A en v1", "maria")
	// y al revés: la página de principal sigue siendo la suya
	pa = body(e.get(t, "/equipo/jig/archivo/@2/a.go"))
	if strings.Contains(pa, "arregla A en v1") {
		t.Error("principal@2 no puede mostrar el cambio de v1")
	}
	if w := e.get(t, "/equipo/jig/archivo/@3/notas.txt"); w.Code != http.StatusNotFound {
		t.Errorf("notas.txt no existe en principal: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/archivo/v1@3/notas.txt"); w.Code != 200 || !strings.Contains(body(w), "solo v1") {
		t.Errorf("notas.txt en v1@3: %d", w.Code)
	}
	// una carpeta que se llame `algo@3` en principal no es un tronco que no existe
	if w := e.get(t, "/equipo/jig/archivo/zz@3/x.go"); w.Code != http.StatusNotFound {
		t.Errorf("ruta sin tronco: %d", w.Code)
	}
}

func TestTroncoArchivoTraeAutoriaDeJig(t *testing.T) {
	e := newTrunkEnv(t)
	w := e.get(t, "/equipo/jig/archivo/v1@2/a.go")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("archivo en v1@2: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "autoría de v1", b, `id="L3"`, "Miras el tronco",
		`class="bl-n" href="/equipo/jig/comparar/v1@1..2">@2`, `class="bl-n" href="/equipo/jig/comparar/v1@0..1">@1`, "arregla A en v1", "maria",
		"/equipo/jig/historia-lineas/v1@2/a.go?l=3&amp;antes=2", `data-base="/equipo/jig/archivo/v1@2/a.go"`, `/equipo/jig/historia/a.go?hasta=v1@2`)
	if n := strings.Count(b, `class="bl-n"`); n != 2 {
		t.Errorf("la columna debe agrupar bloques: %d cabeceras, quería 2", n)
	}
	// «ver antes» se queda en el tronco que se mira
	antes := e.get(t, "/equipo/jig/historia-lineas/v1@2/a.go?l=3&antes=2")
	if to := antes.Header().Get("Location"); antes.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/equipo/jig/archivo/v1@1/a.go#L") {
		t.Errorf("antes de v1@2: %d %q", antes.Code, to)
	}
	// los nombres definidos en el tronco son pulsables y abren su índice, no el de principal
	mustContain(t, "símbolos en la vista de v1", b, "data-sim-abrir", `class="sim" href="/equipo/jig/simbolos?q=A&amp;tronco=v1&amp;en=v1@2"`,
		`data-en="v1@2"`, `data-esquema="/equipo/jig/simbolos/archivo/@2/a.go?tronco=v1"`)
	// la edición sigue siendo de principal
	for _, no := range []string{"/editar/", "/eliminar/"} {
		if strings.Contains(b, no) {
			t.Errorf("en otro tronco no puede haber %q", no)
		}
	}
	// el crudo es del tronco y su @N
	w = e.get(t, "/equipo/jig/crudo/v1@2/a.go")
	if w.Code != 200 || body(w) != "package a\n\nfunc A() { v1() }\n" {
		t.Errorf("crudo de v1@2: %d %q", w.Code, body(w))
	}
	if w.Header().Get("Cache-Control") != "private, no-store" {
		t.Errorf("el crudo de un @N del tronco privado no se guarda: %q", w.Header().Get("Cache-Control"))
	}
}

func TestTroncoHistoriaYComparar(t *testing.T) {
	e := newTrunkEnv(t)
	b := body(e.get(t, "/equipo/jig/historia/a.go?hasta=v1@tip"))
	mustContain(t, "historia de a.go en v1", b, "añade notas", "arregla A en v1", "nace de principal@1", "/equipo/jig/comparar/v1@2..3?ruta=a.go",
		"/equipo/jig/comparar/v1@1..2?ruta=a.go", "/equipo/jig/archivo/v1@3/a.go", "Miras el tronco")
	if strings.Contains(b, "git <code>") {
		t.Error("el espejo Git es el de principal: no se mezcla")
	}
	// la historia de una carpeta no la da jig en otro tronco: se dice
	b = body(e.get(t, "/equipo/jig/historia/docs?hasta=v1@tip"))
	mustContain(t, "carpeta", b, "solo se lee en principal")
	// el proyecto entero
	b = body(e.get(t, "/equipo/jig/historia?hasta=v1@tip"))
	mustContain(t, "historia del tronco", b, "añade notas", "arregla A en v1")
	// una historia que corta en un @N del tronco
	b = body(e.get(t, "/equipo/jig/historia/a.go?hasta=v1@2"))
	if strings.Contains(b, "añade notas") {
		t.Error("hasta v1@2 no entra v1@3")
	}
	// principal sigue con su índice
	mustContain(t, "principal", body(e.get(t, "/equipo/jig/historia/a.go")), "A llama a x")

	w := e.get(t, "/equipo/jig/comparar/v1@1..3?ruta=a.go")
	b = body(w)
	if w.Code != 200 {
		t.Fatalf("comparar en v1: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "comparar", b, "/equipo/jig/diff-rango/v1@1..3?ruta=a.go", "Cambios incluidos", "añade notas", "arregla A en v1", "Miras el tronco")
	w = e.get(t, "/equipo/jig/diff-rango/v1@1..3?ruta=a.go")
	if w.Code != 200 || !strings.Contains(body(w), "v1()") {
		t.Errorf("el diff del rango debe ser el del tronco: %d %s", w.Code, body(w))
	}
	if w := e.get(t, "/equipo/jig/comparar/zz@1..3"); w.Code != http.StatusNotFound {
		t.Errorf("tronco inexistente al comparar: %d", w.Code)
	}
	// entre dos troncos: los archivos tal como quedan en cada punto
	w = e.get(t, "/equipo/jig/comparar/@3..v1@3")
	b = body(w)
	if w.Code != 200 {
		t.Fatalf("comparar entre troncos: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "entre troncos", b, "/equipo/jig/diff-rango/@3..v1@3", `<span class="mono">principal@1</span>`)
	// no hay un rango de @N entre dos troncos: se lista lo que tiene cada lado desde donde se separan, sin mezclarlos
	iTo, iFrom := strings.Index(b, "Solo en v1@3"), strings.Index(b, "Solo en @3")
	if iTo < 0 || iFrom < iTo {
		t.Fatalf("entre troncos: faltan las listas de cada lado (%d, %d)", iTo, iFrom)
	}
	mustContain(t, "solo en v1", b[iTo:iFrom], "añade notas", "arregla A en v1")
	mustContain(t, "solo en principal", b[iFrom:], "A llama a x", "añade B")
	if strings.Contains(b[iTo:iFrom], "A llama a x") || strings.Contains(b[iFrom:], "arregla A en v1") {
		t.Error("los cambios de un lado no van en la lista del otro")
	}
	if strings.Contains(b, "crea el paquete") || strings.Contains(b, "nace de principal@1") {
		t.Error("lo común y el nacimiento del tronco no son cambios de un lado")
	}
	w = e.get(t, "/equipo/jig/diff-rango/@3..v1@3")
	if b = body(w); w.Code != 200 || !strings.Contains(b, "notas.txt") {
		t.Errorf("el diff entre principal y v1: %d %s", w.Code, b)
	}
	for _, mal := range []string{"/equipo/jig/comparar/@3..v1@99", "/equipo/jig/comparar/v1@1..zz@1", "/equipo/jig/diff-rango/@99..v1@1"} {
		if w := e.get(t, mal); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", mal, w.Code)
		}
	}
}

func TestTroncoLoQueSoloCubrePrincipalLoDice(t *testing.T) {
	e := newTrunkEnv(t)
	for _, url := range []string{"/equipo/jig/buscar?q=func&modo=cambios&tronco=v1"} {
		w := e.get(t, url)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d", url, w.Code)
		}
		mustContain(t, url, body(w), "solo cubre principal", "/equipo/jig/arbol/v1@tip")
	}
	for url, want := range map[string]string{
		"/equipo/jig/editar/v1@2/a.go":                   "La edición solo cubre principal",
		"/equipo/jig/crear/v1@tip/":                      "La edición solo cubre principal",
		"/equipo/jig/descargar/produccion.zip?tronco=v1": "Los marcadores son de principal",
	} {
		if w := e.get(t, url); w.Code != http.StatusNotFound || !strings.Contains(body(w), want) {
			t.Errorf("%s: %d, quería %q", url, w.Code, want)
		}
	}
	for url, name := range map[string]string{
		"/equipo/jig/descargar/v1@2.zip":               "jig-v1-@2.zip",
		"/equipo/jig/descargar/punta.tar.gz?tronco=v1": "jig-v1-@3.tar.gz",
	} {
		w := e.get(t, url)
		if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Disposition"), name) {
			t.Errorf("%s: %d %q, quería %s", url, w.Code, w.Header().Get("Content-Disposition"), name)
		}
	}
	b := body(e.get(t, "/equipo/jig/historia/docs?hasta=v1@tip"))
	mustContain(t, "historia de carpeta en v1", b, "La historia de una carpeta solo se lee en principal", `href="/equipo/jig/historia/docs"`, "Ver la carpeta")
	if w := e.get(t, "/equipo/jig/comparar"); w.Code != http.StatusOK {
		t.Errorf("/comparar sin rango enseña el formulario: %d", w.Code)
	}
	mustContain(t, "formulario", body(e.get(t, "/equipo/jig/comparar")), `name="de" value="@2"`, `name="a" value="@3"`)
	if w := e.get(t, "/equipo/jig/comparar?de=x&a=@2"); w.Code != http.StatusBadRequest || !strings.Contains(body(w), `name="de" value="x"`) {
		t.Errorf("rango mal escrito: %d", w.Code)
	}
}

func TestTroncoSimbolosDeOtroTronco(t *testing.T) {
	e := newTrunkEnv(t)
	w := e.get(t, "/equipo/jig/simbolos?q=A&en=v1@2")
	b := body(w)
	if w.Code != http.StatusOK {
		t.Fatalf("símbolos de v1: %d %s", w.Code, b[:min(len(b), 300)])
	}
	// La definición y sus líneas son las de v1 en ese @N, con sus enlaces en el tronco.
	mustContain(t, "símbolos de v1", b, "v1@2", "/equipo/jig/archivo/v1@2/a.go#L3", "v1()", `name="tronco" value="v1"`)
	if strings.Contains(b, "solo cubre principal") {
		t.Error("sigue diciendo que solo cubre principal")
	}
}

func TestTroncoRaizTraeSuAcercaDe(t *testing.T) {
	e := newTrunkEnv(t)
	w := e.get(t, "/equipo/jig/arbol/v1@tip")
	b := body(w)
	if w.Code != http.StatusOK {
		t.Fatalf("raíz de v1: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "«Acerca de» de v1", b, "Acerca de", "Quién más aportó",
		`href="/equipo/jig/tronco?tronco=v1&amp;agente=maria"`, `/equipo/jig/comparar/v1@2..3`, "Lenguajes")
}

func TestTroncoPanelDeSimbolosLeeElTronco(t *testing.T) {
	e := newTrunkEnv(t)
	for url, want := range map[string][]string{
		"/equipo/jig/simbolos/definiciones?nombre=A&en=v1@2":            {"/equipo/jig/archivo/v1@2/a.go#L3", "simbolos/referencias?nombre=A&amp;en=v1@2"},
		"/equipo/jig/simbolos/referencias?nombre=v1&en=v1@2":            {"/equipo/jig/archivo/v1@2/a.go#L3"},
		"/equipo/jig/simbolos/archivo/@2/a.go?tronco=v1":                {"data-sim-lista", ">A<"},
		"/equipo/jig/simbolos/definiciones?nombre=A&en=v1@3&desde=a.go": {`href="#L3"`},
	} {
		w := e.get(t, url)
		b := body(w)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", url, w.Code, b[:min(len(b), 300)])
		}
		mustContain(t, url, b, want...)
	}
	if w := e.get(t, "/equipo/jig/simbolos/definiciones?nombre=A&en=v1@9"); w.Code != http.StatusBadRequest {
		t.Errorf("un @N que el tronco no tiene: %d", w.Code)
	}
}

func TestTroncoPaginaTroncoLeeLog(t *testing.T) {
	e := newTrunkEnv(t)
	w := e.get(t, "/equipo/jig/tronco?tronco=v1")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("tronco v1: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "Tronco de v1", b, "añade notas", "arregla A en v1", "nace de principal@1", "maria", "/equipo/jig/comparar/v1@2..3", "Miras el tronco")
	if strings.Contains(b, "A llama a x") {
		t.Error("el Tronco de v1 no puede traer cambios de principal")
	}
	if w := e.get(t, "/equipo/jig/tronco?tronco=zz"); w.Code != http.StatusNotFound {
		t.Errorf("tronco inexistente: %d", w.Code)
	}
}

func TestTroncoPaginaTroncoFiltra(t *testing.T) {
	e := newTrunkEnv(t)
	b := expect(t, e.get(t, "/equipo/jig/tronco?tronco=v1&tarea=no-hay-tarea-asi"), 200, "Ningún cambio con esos filtros", "Quitar filtros", `name="tarea"`)
	notContain(t, "filtrado", b, "arregla A en v1")
	expect(t, e.get(t, "/equipo/jig/tronco?tronco=v1&ruta=a.go"), 200, "arregla A en v1", `value="a.go"`)
}

func TestTroncoIrYFormularios(t *testing.T) {
	e := newTrunkEnv(t)
	for _, c := range []struct{ url, to string }{
		{"/equipo/jig/ir?ref=v1@2&ruta=a.go", "/equipo/jig/archivo/v1@2/a.go"},
		{"/equipo/jig/ir?ref=v1@tip", "/equipo/jig/arbol/v1@tip"},
		{"/equipo/jig/ir?ref=v1@tip&ruta=docs/guia.md", "/equipo/jig/archivo/v1@tip/docs/guia.md"},
		{"/equipo/jig/ir?ref=@2&tronco=v1&ruta=docs", "/equipo/jig/arbol/v1@2/docs"},
		{"/equipo/jig/ir?ref=@3&tronco=v1&ruta=docs/nada.md", "/equipo/jig/arbol/v1@3/docs"},
		{"/equipo/jig/ir?ref=punta&ruta=a.go", "/equipo/jig/archivo/a.go"},
		{"/equipo/jig/ir?ref=@2&ruta=a.go", "/equipo/jig/archivo/@2/a.go"},
		{"/equipo/jig/comparar?de=@1&a=@3&tronco=v1", "/equipo/jig/comparar/v1@1..3"},
		{"/equipo/jig/comparar?de=@1&a=@3", "/equipo/jig/comparar/@1..@3"},
	} {
		w := e.get(t, c.url)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != c.to {
			t.Errorf("%s: %d %q, quería %q", c.url, w.Code, w.Header().Get("Location"), c.to)
		}
	}
	if w := e.get(t, "/equipo/jig/ir?ref=v1@99"); w.Code != http.StatusNotFound {
		t.Errorf("v1@99: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/ir?ref=zz@tip"); w.Code != http.StatusNotFound {
		t.Errorf("tronco inexistente: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/ir?ref=v1@x"); w.Code != http.StatusBadRequest {
		t.Errorf("ref mal escrito: %d", w.Code)
	}
	// los formularios de la barra conservan el tronco
	b := body(e.get(t, "/equipo/jig/arbol/v1@2"))
	mustContain(t, "barra", b, `name="tronco" value="v1"`, `/equipo/jig/arbol/v1@tip`)
}
