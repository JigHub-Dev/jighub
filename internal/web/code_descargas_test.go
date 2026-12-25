package web_test

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// dlNode es una entrada del árbol del jigd de juguete de las descargas.
type dlNode struct {
	kind    string // file | symlink
	content []byte
	mode    string
	target  string
}

// dlBigData es un archivo binario de 2,5 MiB: pasa de lo que se lee por adelantado y obliga a pedirlo en varios trozos.
var dlBigData = func() []byte {
	b := make([]byte, 5<<19+17)
	x := uint32(7)
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return b
}()

func dlTree(tx int) map[string]dlNode {
	m := map[string]dlNode{
		"README.md":         {kind: "file", content: []byte("# Hola\n"), mode: "0644"},
		"bin/run.sh":        {kind: "file", content: []byte("#!/bin/sh\necho hi\n"), mode: "0755"},
		"src/main.go":       {kind: "file", content: []byte("package main\n"), mode: "0644"},
		"src/util/u.go":     {kind: "file", content: []byte("package util\n"), mode: "0644"},
		"src/big.bin":       {kind: "file", content: dlBigData, mode: "0644"},
		"vacio.txt":         {kind: "file", content: nil, mode: "0644"},
		"ñandú/árbol.txt":   {kind: "file", content: []byte("hojas\n"), mode: "0644"},
		"enlace":            {kind: "symlink", target: "README.md", mode: "0777"},
		"src/util/a-enlace": {kind: "symlink", target: "../main.go", mode: "0777"},
	}
	if tx >= 2 {
		m["README.md"] = dlNode{kind: "file", content: []byte("# Hola otra vez\n"), mode: "0644"}
		m["docs/x.md"] = dlNode{kind: "file", content: []byte("x\n"), mode: "0644"}
	}
	return m
}

type dlJigd struct {
	client   *jigd.Client
	maxChunk atomic.Int64 // el trozo más grande que se pidió de src/big.bin con `cat` en línea
	// bundle contesta `git_bundle`; nil: un jigd que no la conoce. Se pone antes de la primera petición.
	bundle func(args map[string]any) (any, *jigd.Error)
	nuevos atomic.Int64 // cambios que entraron después de @2
	muchos int          // archivos pequeños de más en la raíz, para las descargas grandes
	// Lecturas de contenido que se pidieron, y cuántas de las próximas tandas contestan «ocupado».
	cats, tandas, ocupado atomic.Int64
	arboles               atomic.Int64 // carpetas listadas con `tree`
}

func (d *dlJigd) tree(tx int) map[string]dlNode {
	m := dlTree(tx)
	for i := range d.muchos {
		m[fmt.Sprintf("m%05d.txt", i)] = dlNode{kind: "file", content: fmt.Appendf(nil, "%d\n", i), mode: "0644"}
	}
	return m
}

// data es lo que jig guarda de una entrada: el contenido de un archivo o el destino de un enlace.
func (n dlNode) data() []byte {
	if n.kind == "symlink" {
		return []byte(n.target)
	}
	return n.content
}

func (n dlNode) hash() string { return fmt.Sprintf("%x", sha256.Sum256(n.data())) }

// dlTimeMs es la hora de entrada de cada @N.
func dlTimeMs(tx int) int64 { return 1797865682000 + int64(tx)*60000 }

func newDlJigd(t *testing.T) *dlJigd {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jd")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	d := &dlJigd{}
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "files": 1, "folder": "f",
			"motive": "m" + strconv.Itoa(tx), "task": "t", "links": 0, "has_notes": false, "time_unix_ms": dlTimeMs(tx)}
	}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		tx := int(num(args["tx"]))
		if tx == 0 {
			tx = 2
		}
		switch op {
		case "git_bundle":
			if d.bundle != nil {
				return d.bundle(args)
			}
		case "ping":
			return map[string]any{"ok": true}, nil
		case "projects":
			return map[string]any{"projects": []string{"jig"}}, nil
		case "trunks": // solo principal
			return map[string]any{"project": "jig", "trunks": []any{map[string]any{"name": "principal", "state": "abierto", "tip": 2, "green": 2}}}, nil
		case "markers":
			return map[string]any{"project": "jig", "tip": 2, "reserved": []any{}, "deleted": []string{"viejo"}, "markers": []any{map[string]any{
				"name": "estable", "kind": "fixed", "tx": 1, "reason": "motivo-del-marcador", "created_by": "ana", "created_ms": dlTimeMs(1)}}}, nil
		case "folders":
			tip := 2 + d.nuevos.Load()
			return map[string]any{"project": "jig", "tip": tip, "folders": []any{},
				"trunk": map[string]any{"tip": tip, "green": 2, "green_full": 2, "green_scope": "full", "incident": nil, "unfull": 0, "unverified": 0, "verifying": false}}, nil
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 2, "reverts": []any{}}, nil
		case "log":
			out := []map[string]any{rec(2), rec(1)}
			return map[string]any{"project": "jig", "tip": 2, "records": out}, nil
		case "show":
			if tx < 1 || tx > 2 {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
			}
			r := rec(tx)
			return map[string]any{"tx": tx, "parent": tx - 1, "agent": "ana", "kind": r["kind"], "motive": r["motive"], "task": "t", "folder": "f",
				"time_unix_ms": dlTimeMs(tx), "files": 1, "links": map[string]any{"in": []any{}, "out": []any{}},
				"agent_says": map[string]any{"motive": r["motive"]}, "server_saw": map[string]any{"batch_size": 1}, "changes": []any{}}, nil
		case "tree":
			d.arboles.Add(1)
			p, _ := args["path"].(string)
			files := d.tree(tx)
			if n, ok := files[p]; ok && p != "" {
				_ = n
				return nil, &jigd.Error{Code: "InvalidArgument", Message: p + " es un archivo"}
			}
			type agg struct{ size, files int }
			kids := map[string]*agg{}
			direct := map[string]dlNode{}
			prefix := ""
			if p != "" {
				prefix = p + "/"
			}
			found := p == ""
			for fp, n := range files {
				if !strings.HasPrefix(fp, prefix) {
					continue
				}
				found = true
				rest := strings.TrimPrefix(fp, prefix)
				if first, _, isDir := strings.Cut(rest, "/"); isDir {
					a := kids[first]
					if a == nil {
						a = &agg{}
						kids[first] = a
					}
					a.size += len(n.content)
					a.files++
				} else {
					direct[rest] = n
				}
			}
			if !found {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			var entries []map[string]any
			for name, n := range direct {
				entries = append(entries, map[string]any{"name": name, "path": prefix + name, "kind": n.kind, "size": len(n.content), "mode": n.mode, "hash": n.hash(), "last_tx": 1, "files": 0})
			}
			for name, a := range kids {
				entries = append(entries, map[string]any{"name": name, "path": prefix + name, "kind": "dir", "size": a.size, "mode": "0755", "hash": nil, "last_tx": 1, "files": a.files})
			}
			// el orden de jigd no es de fiar: que el archivo salga ordenado lo decide jighub
			sort.Slice(entries, func(i, j int) bool { return entries[i]["name"].(string) > entries[j]["name"].(string) })
			return map[string]any{"project": "jig", "tx": tx, "path": p, "entries": entries}, nil
		case "trunk_blobs":
			d.tandas.Add(1)
			if d.ocupado.Add(-1) >= 0 {
				return nil, &jigd.Error{Code: "Busy", Message: "demasiadas pruebas DPoP recientes; espera y reintenta"}
			}
			byHash := map[string][]byte{}
			for _, n := range d.tree(tx) {
				byHash[n.hash()] = n.data()
			}
			// Como jig: 2 MiB por respuesta y, si un contenido no cabe, `next` para seguirlo.
			off, room, blobs := int(num(args["offset"])), 2<<20, []any{}
			wanted, _ := args["hashes"].([]any)
			for _, h := range wanted {
				data, ok := byHash[fmt.Sprint(h)]
				if !ok {
					return nil, &jigd.Error{Code: "NotFound", Message: "ese contenido no es del árbol"}
				}
				if room == 0 {
					break
				}
				from := min(off, len(data))
				to := min(len(data), from+room)
				room, off = room-(to-from), 0
				b := map[string]any{"hash": h, "data": base64.StdEncoding.EncodeToString(data[from:to]), "next": nil}
				if to < len(data) {
					b["next"] = to
					room = 0
				}
				blobs = append(blobs, b)
			}
			return map[string]any{"blobs": blobs}, nil
		case "cat":
			d.cats.Add(1)
			p, _ := args["path"].(string)
			n, ok := d.tree(tx)[p]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			info := map[string]any{"tx": tx, "path": p, "kind": n.kind, "size": len(n.content), "hash": "h", "mode": n.mode, "executable": n.mode == "0755"}
			if n.kind == "symlink" {
				info["target"] = n.target
				return info, nil
			}
			if args["inline"] == true {
				off, ln := int(num(args["offset"])), int(num(args["length"]))
				for p == "src/big.bin" {
					cur := d.maxChunk.Load()
					if int64(ln) <= cur || d.maxChunk.CompareAndSwap(cur, int64(ln)) {
						break
					}
				}
				off = min(off, len(n.content))
				end := min(off+ln, len(n.content))
				info["content_base64"], info["encoding"] = base64.StdEncoding.EncodeToString(n.content[off:end]), "base64"
				info["offset"], info["length"], info["eof"] = off, end-off, end == len(n.content)
			}
			return info, nil
		}
		return nil, &jigd.Error{Code: "InvalidArgument", Message: "operación desconocida: " + op}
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
				res, e := handler(req.Op, req.Args)
				resp := map[string]any{"id": req.ID}
				if e != nil {
					resp["ok"], resp["error"] = false, map[string]any{"code": e.Code, "message": e.Message, "details": e.Details}
				} else {
					resp["ok"], resp["result"] = true, res
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	d.client = jigd.New(filepath.Join(dir, "s"))
	return d
}

func newDlEnv(t *testing.T) (*env, *dlJigd) {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	d := newDlJigd(t)
	srv, err := web.New(context.Background(), cfg, pool, d.client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	return e, d
}

// dlEntry es lo que una prueba ve de cada entrada de un archivo descargado.
type dlEntry struct {
	Kind    string // dir | file | symlink
	Mode    int64
	Content string
	Target  string
	Mod     time.Time
}

func readTarGz(t *testing.T, b []byte) (names []string, got map[string]dlEntry) {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatalf("no es gzip: %v", err)
	}
	tr := tar.NewReader(gz)
	got = map[string]dlEntry{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("tar roto: %v", err)
		}
		body, _ := io.ReadAll(tr)
		e := dlEntry{Mode: h.Mode & 0o777, Content: string(body), Target: h.Linkname, Mod: h.ModTime}
		switch h.Typeflag {
		case tar.TypeDir:
			e.Kind = "dir"
		case tar.TypeSymlink:
			e.Kind = "symlink"
		default:
			e.Kind = "file"
		}
		names = append(names, h.Name)
		got[h.Name] = e
	}
	return
}

func readZip(t *testing.T, b []byte) (names []string, got map[string]dlEntry) {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatalf("no es zip: %v", err)
	}
	got = map[string]dlEntry{}
	for _, f := range zr.File {
		rc, _ := f.Open()
		body, _ := io.ReadAll(rc)
		rc.Close()
		e := dlEntry{Mode: int64(f.Mode().Perm()), Content: string(body), Mod: f.Modified}
		switch {
		case f.Mode().IsDir():
			e.Kind = "dir"
		case f.Mode()&os.ModeSymlink != 0:
			e.Kind, e.Target, e.Content = "symlink", string(body), ""
		default:
			e.Kind = "file"
		}
		names = append(names, f.Name)
		got[f.Name] = e
	}
	return
}

func dlWant(prefix string, tx int, only string) map[string]dlEntry {
	mod := time.UnixMilli(dlTimeMs(tx)).UTC().Truncate(time.Second)
	want := map[string]dlEntry{prefix + "/": {Kind: "dir", Mode: 0o755, Mod: mod}}
	dirs := map[string]bool{}
	for p, n := range dlTree(tx) {
		if only != "" {
			if !strings.HasPrefix(p, only+"/") {
				continue
			}
			p = strings.TrimPrefix(p, only+"/")
		}
		for d := path.Dir(p); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
		e := dlEntry{Kind: n.kind, Content: string(n.content), Mode: 0o644, Mod: mod}
		if n.kind == "symlink" {
			e.Mode, e.Target, e.Content = 0o777, n.target, ""
		} else if n.mode == "0755" {
			e.Mode = 0o755
		}
		want[prefix+"/"+p] = e
	}
	for d := range dirs {
		want[prefix+"/"+d+"/"] = dlEntry{Kind: "dir", Mode: 0o755, Mod: mod}
	}
	return want
}

func dlCompare(t *testing.T, what string, names []string, got, want map[string]dlEntry) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d entradas, quería %d (%v)", what, len(got), len(want), names)
	}
	for name, w := range want {
		g, ok := got[name]
		if !ok {
			t.Errorf("%s: falta %q", what, name)
			continue
		}
		if g.Kind != w.Kind || g.Mode != w.Mode || g.Content != w.Content || g.Target != w.Target {
			t.Errorf("%s: %q es {%s %o %d bytes -> %q}, quería {%s %o %d bytes -> %q}", what, name, g.Kind, g.Mode, len(g.Content), g.Target, w.Kind, w.Mode, len(w.Content), w.Target)
		}
		if !g.Mod.Equal(w.Mod) {
			t.Errorf("%s: %q con fecha %v, quería la del @N (%v)", what, name, g.Mod, w.Mod)
		}
	}
}

func TestDescargasContenidoDeAmbosFormatos(t *testing.T) {
	e, d := newDlEnv(t)
	for _, c := range []struct {
		url, ext string
		tx       int
		prefix   string
		only     string
	}{
		{"/equipo/jig/descargar/@1.tar.gz", "tar.gz", 1, "jig-@1", ""},
		{"/equipo/jig/descargar/@2.zip", "zip", 2, "jig-@2", ""},
		{"/equipo/jig/descargar/punta.tar.gz", "tar.gz", 2, "jig-@2", ""},
		{"/equipo/jig/descargar/punta.zip", "zip", 2, "jig-@2", ""},
		{"/equipo/jig/descargar/@2.zip?ruta=src", "zip", 2, "jig-src-@2", "src"},
		{"/equipo/jig/descargar/@1.tar.gz?ruta=src%2Futil", "tar.gz", 1, "jig-src-util-@1", "src/util"},
	} {
		w := e.get(t, c.url)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", c.url, w.Code, body(w))
		}
		b := w.Body.Bytes()
		var names []string
		var got map[string]dlEntry
		if c.ext == "zip" {
			names, got = readZip(t, b)
		} else {
			names, got = readTarGz(t, b)
		}
		dlCompare(t, c.url, names, got, dlWant(c.prefix, c.tx, c.only))
		// orden estable: el de los nombres, con cada carpeta antes de su contenido
		for i := 1; i < len(names); i++ {
			if strings.TrimSuffix(names[i-1], "/") >= strings.TrimSuffix(names[i], "/") && !strings.HasPrefix(names[i], names[i-1]) {
				t.Errorf("%s: orden inestable: %q antes de %q", c.url, names[i-1], names[i])
			}
		}
		h := w.Header()
		wantCT := map[string]string{"zip": "application/zip", "tar.gz": "application/gzip"}[c.ext]
		if h.Get("Content-Type") != wantCT || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("%s: cabeceras de seguridad: %v", c.url, h)
		}
		wantName := c.prefix + "." + c.ext
		if cd := h.Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") || !strings.Contains(cd, wantName) {
			t.Errorf("%s: Content-Disposition = %q, quería attachment con %q", c.url, cd, wantName)
		}
		if strings.Contains(c.url, "punta") {
			if h.Get("Cache-Control") != "no-store" {
				t.Errorf("%s: la punta no puede cachearse: %q", c.url, h.Get("Cache-Control"))
			}
		} else if h.Get("Cache-Control") != "private, no-store" || h.Get("ETag") == "" {
			t.Errorf("%s: un @N privado no se guarda y lleva ETag: %q %q", c.url, h.Get("Cache-Control"), h.Get("ETag"))
		}
	}
	if m := d.maxChunk.Load(); m > 1<<20 {
		t.Errorf("se pidió un trozo de %d bytes: el archivo grande debe pedirse por trozos de hasta 1 MiB", m)
	}
}

// La punta se guarda unos segundos; el @N recién entrado se baja igual (una CI avisada del cambio no espera).
func TestDescargaDeUnCambioRecienEntrado(t *testing.T) {
	e, d := newDlEnv(t)
	if w := e.get(t, "/equipo/jig/descargar/punta.zip"); w.Code != 200 { // deja @2 guardado como punta
		t.Fatalf("punta: %d", w.Code)
	}
	d.nuevos.Store(1)
	if w := e.get(t, "/equipo/jig/descargar/@3.zip"); w.Code != 200 {
		t.Fatalf("@3 recién entrado: %d %s", w.Code, body(w))
	}
}

func TestDescargasReproducibles(t *testing.T) {
	e, _ := newDlEnv(t)
	for _, u := range []string{"/equipo/jig/descargar/@2.tar.gz", "/equipo/jig/descargar/@2.zip", "/equipo/jig/descargar/@1.zip?ruta=src"} {
		a, b := e.get(t, u).Body.Bytes(), e.get(t, u).Body.Bytes()
		if len(a) == 0 || !bytes.Equal(a, b) {
			t.Errorf("%s: dos descargas del mismo @N difieren (%d y %d bytes)", u, len(a), len(b))
		}
	}
	// la punta y el @N que es la punta dan lo mismo
	if !bytes.Equal(e.get(t, "/equipo/jig/descargar/punta.zip").Body.Bytes(), e.get(t, "/equipo/jig/descargar/@2.zip").Body.Bytes()) {
		t.Error("punta.zip y @2.zip deberían ser iguales con la punta en @2")
	}
	// un @N distinto cambia el contenido
	if bytes.Equal(e.get(t, "/equipo/jig/descargar/@1.zip").Body.Bytes(), e.get(t, "/equipo/jig/descargar/@2.zip").Body.Bytes()) {
		t.Error("@1 y @2 no pueden dar el mismo archivo")
	}
}

func TestDescargasNoExistentes(t *testing.T) {
	e, _ := newDlEnv(t)
	for _, c := range []struct {
		url  string
		code int
	}{
		{"/equipo/jig/descargar/@3.zip", 404},     // más allá de la punta
		{"/equipo/jig/descargar/@99.tar.gz", 404}, // idem
		{"/equipo/jig/descargar/@0.zip", 404},
		{"/equipo/jig/descargar/@abc.zip", 404},
		{"/equipo/jig/descargar/punta.rar", 404},
		{"/equipo/jig/descargar/@2.zip?ruta=no-existe", 404},
		{"/equipo/jig/descargar/@2.zip?ruta=README.md", 404}, // un archivo no es una carpeta
		{"/equipo/jig/descargar/@1.zip?ruta=docs", 404},      // docs todavía no existía en @1
		{"/equipo/jig/descargar/@2.zip?ruta=..%2Fx", 404},
		{"/equipo/nada/descargar/@2.zip", 404},
	} {
		w := e.get(t, c.url)
		if w.Code != c.code {
			t.Errorf("%s: %d, quería %d", c.url, w.Code, c.code)
		}
		if c.code == 404 && strings.Contains(c.url, "@3") {
			mustContain(t, c.url, body(w), "@3", "@2")
		}
	}
}

func TestDescargasLimitesYPuestos(t *testing.T) {
	e, _ := newDlEnv(t)
	// pocos archivos: el tope se mira antes de enviar nada y da 413 con la explicación
	e.srv.SetDescargaTopes(0, 5, 0)
	w := e.get(t, "/equipo/jig/descargar/@2.zip")
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("más de 5 archivos: %d", w.Code)
	}
	b := body(w)
	mustContain(t, "413", b, "demasiado grande", "5 archivos", "archivos")
	if w.Header().Get("Content-Disposition") != "" {
		t.Error("un 413 no debe ser una descarga")
	}
	// una carpeta pequeña sí cabe con el mismo tope
	if w := e.get(t, "/equipo/jig/descargar/@2.zip?ruta=bin"); w.Code != 200 {
		t.Errorf("carpeta pequeña: %d", w.Code)
	}
	// tope de bytes: el archivo grande no cabe, el resto sí
	e.srv.SetDescargaTopes(1<<20, 0, 0)
	if w := e.get(t, "/equipo/jig/descargar/@2.tar.gz"); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("más de 1 MiB: %d", w.Code)
	} else {
		mustContain(t, "413 por bytes", body(w), "demasiado grande", "1,0 MB")
	}
	if w := e.get(t, "/equipo/jig/descargar/@2.tar.gz?ruta=docs"); w.Code != 200 {
		t.Errorf("docs cabe: %d", w.Code)
	}

	// puestos por proyecto: con 1 ocupado, la segunda descarga espera su turno con 429 y Retry-After
	e.srv.SetDescargaTopes(0, 0, 1)
	p, err := e.q.GetProject(context.Background(), store.GetProjectParams{OrgID: orgID(t, e), Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if !e.srv.OcuparDescarga(p.ID) {
		t.Fatal("el primer puesto debía estar libre")
	}
	w = e.get(t, "/equipo/jig/descargar/@2.zip")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("sin puesto: %d Retry-After=%q", w.Code, w.Header().Get("Retry-After"))
	}
	mustContain(t, "429", body(w), "demasiadas descargas")
	e.srv.LiberarDescarga(p.ID)
	if w := e.get(t, "/equipo/jig/descargar/@2.zip"); w.Code != 200 {
		t.Errorf("con el puesto libre: %d", w.Code)
	}
	// y el puesto se devuelve al terminar, también si la descarga falló
	if w := e.get(t, "/equipo/jig/descargar/@2.zip?ruta=nada"); w.Code != 404 {
		t.Errorf("carpeta inexistente: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/descargar/@2.zip"); w.Code != 200 {
		t.Errorf("el puesto no se devolvió tras el 404: %d", w.Code)
	}
}

func orgID(t *testing.T, e *env) uuid.UUID {
	t.Helper()
	org, err := e.q.GetOrgBySlug(context.Background(), "equipo")
	if err != nil {
		t.Fatal(err)
	}
	return org.ID
}

func TestDescargasCondicionalYCliente(t *testing.T) {
	e, _ := newDlEnv(t)
	w := e.get(t, "/equipo/jig/descargar/@1.zip")
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("falta ETag")
	}
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/descargar/@1.zip", nil)
	r.AddCookie(e.cookie)
	r.Header.Set("If-None-Match", etag)
	rec := httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("If-None-Match: %d con %d bytes", rec.Code, rec.Body.Len())
	}
	// el etag no sirve para otra carpeta ni otro formato
	r = httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/descargar/@1.tar.gz", nil)
	r.AddCookie(e.cookie)
	r.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	e.h.ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Errorf("otro formato con el mismo etag: %d", rec.Code)
	}
	// un cliente que corta antes de empezar no deja el puesto ocupado ni escribe nada
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r = httptest.NewRequest(http.MethodGet, "http://localhost:8080/equipo/jig/descargar/@2.zip", nil).WithContext(ctx)
	r.AddCookie(e.cookie)
	rec = httptest.NewRecorder()
	func() {
		defer func() { _ = recover() }() // si ya había enviado cabeceras, cortar la conexión es lo correcto
		e.h.ServeHTTP(rec, r)
	}()
	// Con el contexto cancelado las comprobaciones de acceso pueden contestar con un error; lo que no sale es el archivo.
	if rec.Code < 400 && rec.Body.Len() > 0 {
		t.Errorf("con el cliente ya ido se escribieron %d bytes", rec.Body.Len())
	}
	if w := e.get(t, "/equipo/jig/descargar/@2.zip"); w.Code != 200 {
		t.Errorf("tras cancelar: %d", w.Code)
	}
}

func TestDescargasMenuEnLaPagina(t *testing.T) {
	e, _ := newDlEnv(t)
	b := body(e.get(t, "/equipo/jig/arbol/"))
	mustContain(t, "portada", b, "Descargar", `href="/equipo/jig/descargar/punta.zip"`, `href="/equipo/jig/descargar/punta.tar.gz"`, ".tar.gz", "download")
	b = body(e.get(t, "/equipo/jig/arbol/@1/src"))
	mustContain(t, "carpeta en @1", b, `href="/equipo/jig/descargar/@1.zip?ruta=src"`, `href="/equipo/jig/descargar/@1.tar.gz?ruta=src"`, `hx-boost="false"`)
	if strings.Contains(b, "/descargar/punta") {
		t.Error("en un @N antiguo el menú descarga ese @N, no la punta")
	}
}

func TestNombresConBarraInvertidaSeLeen(t *testing.T) {
	for _, vale := range []string{`back\slash.txt`, `a/b\c`, `..a`} {
		if got, err := web.CleanPath(vale); err != nil || got != vale {
			t.Errorf("%q: %q %v", vale, got, err)
		}
	}
	for _, sale := range []string{"..", "a/../b", `a\..\b`, `..\x`} {
		if _, err := web.CleanPath(sale); err == nil {
			t.Errorf("%q: debía rechazarse", sale)
		}
	}
}

// Una descarga de miles de archivos lee por grupos y, si jig está ocupado, se le espera en vez de cortar.
func TestDescargaGrandeNoAgotaAJig(t *testing.T) {
	e, d := newDlEnv(t)
	d.muchos = 1200
	d.client.RetryPause(time.Millisecond)
	d.ocupado.Store(5) // más de lo que reintenta una petición suelta
	w := e.get(t, "/equipo/jig/descargar/punta.tar.gz")
	if w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	_, got := readTarGz(t, w.Body.Bytes())
	for _, name := range []string{"jig-@2/m00000.txt", "jig-@2/m01199.txt", "jig-@2/vacio.txt"} {
		if _, ok := got[name]; !ok {
			t.Errorf("falta %s", name)
		}
	}
	if got["jig-@2/m01199.txt"].Content != "1199\n" {
		t.Errorf("contenido: %q", got["jig-@2/m01199.txt"].Content)
	}
	// 1200 archivos en tandas de 500: tres llamadas, más las rechazadas. `cat`, solo el archivo grande, por trozos.
	if tandas, cats := d.tandas.Load(), d.cats.Load(); tandas > 5+3 || cats > 4 {
		t.Errorf("tandas=%d cats=%d", tandas, cats)
	}
}

// HEAD contesta con la raíz: las mismas cabeceras y códigos que GET, sin listar las demás carpetas ni leer contenidos.
func TestDescargaHeadNoRecorreElArbol(t *testing.T) {
	for _, u := range []string{"/equipo/jig/descargar/@2.zip", "/equipo/jig/descargar/@2.tar.gz.sha256"} {
		e, d := newDlEnv(t)
		head := func(url string) *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodHead, "http://localhost:8080"+url, nil)
			r.AddCookie(e.cookie)
			w := httptest.NewRecorder()
			e.h.ServeHTTP(w, r)
			return w
		}
		arboles, tandas, cats := d.arboles.Load(), d.tandas.Load(), d.cats.Load()
		h := head(u)
		if h.Code != http.StatusOK || h.Body.Len() != 0 {
			t.Fatalf("HEAD %s: %d con %d bytes", u, h.Code, h.Body.Len())
		}
		if arboles, tandas, cats = d.arboles.Load()-arboles, d.tandas.Load()-tandas, d.cats.Load()-cats; arboles != 1 || tandas != 0 || cats != 0 {
			t.Errorf("HEAD %s: %d tree, %d trunk_blobs y %d cat; quería solo el tree de la raíz", u, arboles, tandas, cats)
		}
		g := e.get(t, u)
		for _, name := range []string{"Content-Type", "Content-Disposition", "Content-Security-Policy", "X-Content-Type-Options", "Cache-Control", "ETag"} {
			// la suma sale con la política de las páginas, cuyo nonce es de cada petición
			if hv, gv := sinNonce(h.Header().Get(name)), sinNonce(g.Header().Get(name)); hv != gv {
				t.Errorf("%s: %s es %q en HEAD y %q en GET", u, name, hv, gv)
			}
		}
		if strings.HasSuffix(u, ".sha256") && h.Header().Get("Content-Length") != strconv.Itoa(g.Body.Len()) {
			t.Errorf("%s: Content-Length %q en HEAD, GET manda %d bytes", u, h.Header().Get("Content-Length"), g.Body.Len())
		}
		if w := head("/equipo/jig/descargar/@2.zip?ruta=no-existe"); w.Code != http.StatusNotFound {
			t.Errorf("HEAD de una carpeta que no existe: %d", w.Code)
		}
		e.srv.SetDescargaTopes(0, 5, 0)
		if w := head("/equipo/jig/descargar/@2.zip"); w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("HEAD por encima del tope: %d", w.Code)
		}
	}
}

var nonceDeCSP = regexp.MustCompile(`'nonce-[^']*'`)

func sinNonce(v string) string { return nonceDeCSP.ReplaceAllString(v, "'nonce'") }

// pideArboles baja url y dice cuántas carpetas listó jig para servirla.
func pideArboles(t *testing.T, e *env, d *dlJigd, url string) (*httptest.ResponseRecorder, int64) {
	t.Helper()
	antes := d.arboles.Load()
	w := e.get(t, url)
	if w.Code != http.StatusOK {
		t.Fatalf("%s: %d %s", url, w.Code, body(w))
	}
	return w, d.arboles.Load() - antes
}

// Un @N ya recorrido no se vuelve a listar, y lo recordado conserva el permiso de ejecución y los enlaces.
func TestDescargaRecuerdaElArbolDeUnCambio(t *testing.T) {
	e, d := newDlEnv(t)
	primera, n := pideArboles(t, e, d, "/equipo/jig/descargar/@2.zip")
	if n != 6 { // la raíz, bin, docs, src, src/util y ñandú
		t.Fatalf("primera descarga: %d tree", n)
	}
	otra, n := pideArboles(t, e, d, "/equipo/jig/descargar/@2.zip")
	if n != 0 {
		t.Errorf("segunda descarga: %d tree, quería 0", n)
	}
	if !bytes.Equal(primera.Body.Bytes(), otra.Body.Bytes()) {
		t.Error("lo recordado da otro archivo")
	}
	names, got := readZip(t, otra.Body.Bytes())
	dlCompare(t, "segunda descarga", names, got, dlWant("jig-@2", 2, ""))
	for _, u := range []string{"/equipo/jig/descargar/@2.tar.gz", "/equipo/jig/descargar/@2.zip?ruta=src"} {
		if _, n := pideArboles(t, e, d, u); n != 0 {
			t.Errorf("%s: %d tree, quería 0", u, n)
		}
	}
	if _, n := pideArboles(t, e, d, "/equipo/jig/descargar/@1.zip"); n == 0 {
		t.Error("@1 es otro árbol: no sirve la lista de @2")
	}
}

func TestPortadaYDescargaCompartenElArbol(t *testing.T) {
	const lenguajes = "/equipo/jig/acerca/lenguajes?tx=2" // espera a que termine el conteo
	e, d := newDlEnv(t)
	pideArboles(t, e, d, "/equipo/jig/")
	w, _ := pideArboles(t, e, d, lenguajes)
	mustContain(t, "lenguajes", body(w), "Go")
	g, n := pideArboles(t, e, d, "/equipo/jig/descargar/@2.zip")
	if n != 1 { // la raíz: el explorador no guarda modos ni huellas
		t.Errorf("descarga tras la portada: %d tree, quería 1", n)
	}
	names, got := readZip(t, g.Body.Bytes())
	dlCompare(t, "descarga tras la portada", names, got, dlWant("jig-@2", 2, ""))

	e, d = newDlEnv(t)
	pideArboles(t, e, d, "/equipo/jig/descargar/@2.zip")
	w, n = pideArboles(t, e, d, lenguajes)
	mustContain(t, "lenguajes tras la descarga", body(w), "Go")
	if n > 1 { // como mucho, la raíz del explorador
		t.Errorf("lenguajes tras la descarga: %d tree, quería 1", n)
	}
}

// Cada lista tiene un tope en bytes: lo que no cabe se vuelve a pedir y la descarga sale igual.
func TestListaDelArbolRespetaElTope(t *testing.T) {
	const u = "/equipo/jig/descargar/@2.zip"
	e, d := newDlEnv(t)
	e.srv.SetTopeArbol(1)
	pideArboles(t, e, d, u)
	if _, n := pideArboles(t, e, d, u); n != 6 || e.srv.PesoArbol() != 0 {
		t.Errorf("sin sitio: %d tree y %d bytes guardados, quería 6 y 0", n, e.srv.PesoArbol())
	}
	const tope = 1500 // la raíz y alguna carpeta más, no todas
	e.srv.SetTopeArbol(tope)
	primera, _ := pideArboles(t, e, d, u)
	otra, n := pideArboles(t, e, d, u)
	if n == 0 || n >= 6 {
		t.Errorf("con sitio para parte: %d tree, quería entre 1 y 5", n)
	}
	if peso := e.srv.PesoArbol(); peso == 0 || peso > tope {
		t.Errorf("la lista pesa %d bytes, con un tope de %d", peso, tope)
	}
	if !bytes.Equal(primera.Body.Bytes(), otra.Body.Bytes()) {
		t.Error("completar la lista a medias da otro archivo")
	}
}
