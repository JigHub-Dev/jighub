package web_test

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// codeJigd es un jigd de juguete con un proyecto `jig` de 3 cambios que reescriben a.go:
//
//	@1 ana  crea a.go y README.md
//	@2 ana  añade func B
//	@3 luis cambia func A
//
// Habla como el jigd de P4: `tree` con `last_tx`, `blame` de archivo entero y `cat` con el contenido en línea (sin ruta local).
func codeJigd(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jc")
	t.Cleanup(func() { os.RemoveAll(dir) })
	blobs := filepath.Join(dir, "blobs")
	_ = os.MkdirAll(blobs, 0o755)
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	versions := map[int]map[string]string{
		1: {"a.go": "package a\n\nfunc A() {}\n", "README.md": "# Hola\n\nVer [a](a.go).\n"},
		2: {"a.go": "package a\n\nfunc A() {}\nfunc B() {}\n", "README.md": "# Hola\n\nVer [a](a.go).\n"},
		3: {"a.go": "package a\n\nfunc A() { x() }\nfunc B() {}\n", "README.md": "# Hola\n\nVer [a](a.go).\n"},
	}
	// Para las citas de líneas (code_lineas_test.go): uno largo y otro con claves de mentira, partidas para que no salten aquí.
	var largo strings.Builder
	for i := 1; i <= 100; i++ {
		largo.WriteString("linea " + strconv.Itoa(i) + "\n")
	}
	versions[3]["largo.txt"] = largo.String()
	versions[3]["claves.go"] = "package a\n\nconst t = \"jh_pat_" + tokenDeMentira + "\"\n\nconst k = `-----BEGIN " + "PRIVATE KEY-----\n" +
		pemDeMentira + "\n" + pemDeMentira + "\n-----END PRIVATE KEY-----`\nconst fin = 1\n"
	agents := map[int]string{1: "ana", 2: "ana", 3: "luis"}
	motives := map[int]string{1: "crea el paquete", 2: "añade B", 3: "A llama a x"}
	touched := map[int][]map[string]any{
		1: {{"op": "add", "path": "a.go", "size": 23}, {"op": "add", "path": "README.md", "size": 30}},
		2: {{"op": "modify", "path": "a.go", "size": 36}},
		3: {{"op": "modify", "path": "a.go", "size": 42}},
	}
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": agents[tx], "kind": map[string]any{"type": "land"}, "files": len(touched[tx]), "folder": "f",
			"motive": motives[tx], "task": "tarea " + strconv.Itoa(tx), "links": 0, "has_notes": false, "time_unix_ms": 1797865682778 + int64(tx)*60000}
	}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		tx := int(num(args["tx"]))
		switch op {
		case "ping":
			return map[string]any{"ok": true}, nil
		case "projects":
			return map[string]any{"projects": []string{"jig"}}, nil
		case "folders":
			return map[string]any{"project": "jig", "tip": 3, "folders": []any{},
				"trunk": map[string]any{"tip": 3, "green": 3, "green_full": 3, "green_scope": "full", "incident": nil, "unfull": 0, "unverified": 0, "verifying": false}}, nil
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 3, "reverts": []any{}}, nil
		case "log":
			from, to, limit := int(num(args["from"])), int(num(args["to"])), int(num(args["limit"]))
			out := []map[string]any{}
			for n := 3; n >= 1; n-- {
				if (to == 0 || n <= to) && n >= from && len(out) < limit {
					out = append(out, rec(n))
				}
			}
			return map[string]any{"project": "jig", "tip": 3, "records": out}, nil
		case "show":
			if tx < 1 || tx > 3 {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe"}
			}
			r := rec(tx)
			return map[string]any{"tx": tx, "parent": tx - 1, "agent": r["agent"], "kind": r["kind"], "motive": r["motive"], "task": r["task"], "folder": "f",
				"time_unix_ms": r["time_unix_ms"], "files": len(touched[tx]), "links": map[string]any{"in": []any{}, "out": []any{}},
				"agent_says": map[string]any{"motive": r["motive"]}, "server_saw": map[string]any{"batch_size": 1}, "changes": touched[tx]}, nil
		case "cat":
			if tx == 0 {
				tx = 3
			}
			path, _ := args["path"].(string)
			if path == "" || path == "." {
				return map[string]any{"tx": tx, "path": path, "kind": "dir"}, nil
			}
			content, ok := versions[tx][path]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + path}
			}
			info := map[string]any{"tx": tx, "path": path, "kind": "file", "size": len(content), "hash": "h" + strconv.Itoa(tx) + path, "mode": "0644"}
			if args["inline"] == true {
				off, ln := int(num(args["offset"])), int(num(args["length"]))
				off = min(off, len(content))
				end := min(off+ln, len(content))
				info["content"], info["encoding"], info["offset"], info["length"], info["eof"] = content[off:end], "utf8", off, end-off, end == len(content)
				return info, nil
			}
			return info, nil
		case "tree":
			if tx == 0 {
				tx = 3
			}
			if p, _ := args["path"].(string); p != "" {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			entries := []map[string]any{}
			for _, name := range []string{"README.md", "a.go"} {
				content, ok := versions[tx][name]
				if !ok {
					continue
				}
				last := 0
				for n := 1; n <= tx; n++ {
					for _, c := range touched[n] {
						if c["path"] == name {
							last = n
						}
					}
				}
				entries = append(entries, map[string]any{"name": name, "path": name, "kind": "file", "size": len(content), "mode": "0644", "hash": "h" + strconv.Itoa(tx) + name, "last_tx": last, "files": 0})
			}
			return map[string]any{"project": "jig", "tx": tx, "path": "", "entries": entries}, nil
		case "trunk_blobs": // las descargas leen por grupos, por la huella que da `tree`
			blobs := []any{}
			wanted, _ := args["hashes"].([]any)
			for _, h := range wanted {
				data, found := "", false
				for n, files := range versions {
					for name, content := range files {
						if h == "h"+strconv.Itoa(n)+name {
							data, found = content, true
						}
					}
				}
				if !found {
					return nil, &jigd.Error{Code: "NotFound", Message: "ese contenido no es del árbol"}
				}
				blobs = append(blobs, map[string]any{"hash": h, "data": base64.StdEncoding.EncodeToString([]byte(data)), "next": nil})
			}
			return map[string]any{"blobs": blobs}, nil
		case "blame":
			if tx == 0 {
				tx = 3
			}
			path, _ := args["path"].(string)
			renamed := map[string][]string{"a.go": {"viejo.go"}}
			// quién escribió cada línea de cada versión (lo que calcularía jig)
			attr := map[string]map[int][]int{
				"a.go":      {1: {1, 1, 1}, 2: {1, 1, 1, 2}, 3: {1, 1, 3, 2}},
				"README.md": {1: {1, 1, 1}, 2: {1, 1, 1}, 3: {1, 1, 1}},
			}
			if args["follow_renames"] != true { // jighub siempre pide seguir los renombres
				return nil, &jigd.Error{Code: "InvalidArgument", Message: "falta follow_renames"}
			}
			lineTx, ok := attr[path][tx]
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
				ranges = append(ranges, map[string]any{"from": from + 1, "to": to + 1, "tx": n, "agent": agents[n], "motive": motives[n], "task": "t", "time_unix_ms": 1797865682778 + int64(n)*60000})
				from = to + 1
			}
			return map[string]any{"project": "jig", "path": path, "tx": tx, "content_hash": "x", "lines": len(lineTx), "ranges": ranges, "truncated": false, "follow_renames": true, "renamed_from": renamed[path]}, nil
		case "git_index": // el espejo exportó @1 y @2; @3 todavía no
			return map[string]any{"project": "jig", "from": 1, "to": 3, "tip": 3, "exported_up_to": 2, "more": false, "entries": []any{
				map[string]any{"tx": 1, "commit": "1111111aaaaaaaa", "exported": true},
				map[string]any{"tx": 2, "commit": "2222222bbbbbbbb", "exported": true},
				map[string]any{"tx": 3, "commit": nil, "exported": false}}}, nil
		case "search":
			return map[string]any{"query": args["query"], "mode": "", "code": []any{map[string]any{"path": "a.go", "start": 3, "end": 4, "score": 0.9, "snippet": []string{"func A() { x() }", "func B() {}"}}},
				"changes": []any{map[string]any{"tx": 3, "agent": "luis", "motive": "A llama a x", "task": "tarea 3", "score": 0.5, "time_unix_ms": 1797865802778}},
				"engine":  map[string]any{"id": "e5-small", "semantic": true, "note": ""}, "index": map[string]any{"state": "fresh", "rows": 3, "tip": 3}}, nil
		case "diff":
			return map[string]any{"label": map[string]any{"kind": "range", "tx": 3, "motive": "m"}, "matching": 1, "shown": 1, "next": nil, "added": 1, "removed": 1, "files": []any{
				map[string]any{"path": "a.go", "op": "modify", "added": 1, "removed": 1, "diff": "--- a/a.go\n+++ b/a.go\n@@ -3 +3 @@\n-func A() {}\n+func A() { x() }\n"}}}, nil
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

// eachJigd corre una prueba con un entorno nuevo.
func eachJigd(t *testing.T, f func(t *testing.T, e *env)) { f(t, newCodeEnv(t)) }

func newCodeEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, codeJigd(t))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	return e
}

func mustContain(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s: falta %q en:\n%s", what, w, got[:min(len(got), 1500)])
		}
	}
}

func TestCodeExplorerListsOnlyNames(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		w := e.get(t, "/equipo/jig/arbol/")
		b := body(w)
		if w.Code != 200 {
			t.Fatalf("portada: %d %s", w.Code, b[:min(len(b), 300)])
		}
		// la lista de archivos es solo nombres: sin último cambio, agente, motivo ni @N por fila
		mustContain(t, "portada", b, "a.go", "README.md", `class="caja cod-lista"`)
		i := strings.Index(b, `class="caja cod-lista"`)
		lista := b[i : i+strings.Index(b[i:], "</section>")]
		for _, no := range []string{"luis", "A llama a x", "/equipo/jig/cambio/"} {
			if strings.Contains(lista, no) {
				t.Errorf("la lista no debe llevar %q", no)
			}
		}
		// los enlaces relativos del README apuntan al mismo @N
		mustContain(t, "README en Inicio", body(e.get(t, "/equipo/jig/")), `href="/equipo/jig/archivo/@3/a.go"`)

		w = e.get(t, "/equipo/jig/arbol/@1")
		b = body(w)
		if w.Code != 200 {
			t.Fatalf("árbol en @1: %d", w.Code)
		}
		mustContain(t, "árbol en @1", b, "Miras", "Ver la punta", "/equipo/jig/arbol/@1")
		if strings.Contains(b, "luis") {
			t.Error("en @1 no puede aparecer un cambio de @3")
		}
		if w := e.get(t, "/equipo/jig/arbol/@99"); w.Code != http.StatusNotFound {
			t.Errorf("@99 debe dar 404, dio %d", w.Code)
		}
	})
}

func TestCodeFileHasSyntaxAndLineAuthorship(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		w := e.get(t, "/equipo/jig/archivo/a.go")
		b := body(w)
		if w.Code != 200 {
			t.Fatalf("archivo: %d %s", w.Code, b[:min(len(b), 300)])
		}
		mustContain(t, "archivo", b, `id="L1"`, `id="L4"`, `<span class="hl-kn">package</span>`, "Go")
		// autoría: línea 1 y 2 de @1 (ana), línea 3 de @3 (luis), línea 4 de @2 (ana)
		mustContain(t, "renombre", b, "antes se llamó", "viejo.go")
		mustContain(t, "autoría", b, `class="bl-n" href="/equipo/jig/cambio/1">@1`, `class="bl-n" href="/equipo/jig/cambio/3">@3`, `class="bl-n" href="/equipo/jig/cambio/2">@2`, "A llama a x", "añade B")
		if n := strings.Count(b, `class="bl-n"`); n != 3 {
			t.Errorf("la columna debe agrupar bloques: %d cabeceras, quería 3", n)
		}
		// en @2 la línea 3 todavía era de ana
		b = body(e.get(t, "/equipo/jig/archivo/@2/a.go"))
		if strings.Contains(b, "luis") || strings.Contains(b, "A llama a x") {
			t.Error("en @2 no existe el cambio de luis")
		}
		mustContain(t, "@2", b, "/equipo/jig/cambio/2", "Enlace permanente", `data-base="/equipo/jig/archivo/@2/a.go"`)
		// permalink con @N y rango de líneas: la página existe tal cual
		if w := e.get(t, "/equipo/jig/archivo/@3/a.go"); w.Code != 200 {
			t.Errorf("permalink: %d", w.Code)
		}
		if w := e.get(t, "/equipo/jig/archivo/@3/no-existe.go"); w.Code != http.StatusNotFound {
			t.Errorf("archivo inexistente: %d", w.Code)
		}
		if w := e.get(t, "/equipo/jig/archivo/@3/../a.go"); w.Code == 200 {
			t.Error("una ruta con .. no debe servirse")
		}
	})
}

func TestCodeMarkdownRendersAndRawIsImmutable(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		b := body(e.get(t, "/equipo/jig/archivo/README.md"))
		mustContain(t, "markdown", b, "<h2", "Hola", `href="/equipo/jig/archivo/@3/a.go"`)
		b = body(e.get(t, "/equipo/jig/archivo/README.md?fuente=1"))
		mustContain(t, "fuente", b, `id="L1"`)

		w := e.get(t, "/equipo/jig/crudo/@3/a.go")
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/plain") {
			t.Fatalf("crudo: %d %q", w.Code, w.Header().Get("Content-Type"))
		}
		if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
			t.Errorf("el crudo de un @N privado no se guarda: %q", cc)
		}
		if w.Header().Get("ETag") == "" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Error("falta ETag o la CSP de sandbox")
		}
		if got := body(w); got != "package a\n\nfunc A() { x() }\nfunc B() {}\n" {
			t.Errorf("contenido crudo: %q", got)
		}
	})
}

func TestCodeHistoryCompareAndGoTo(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		b := body(e.get(t, "/equipo/jig/historia/a.go"))
		mustContain(t, "git", b, "git <code>1111111</code>", "git <code>2222222</code>")
		if strings.Contains(b, "3333333") || strings.Count(b, "git <code>") != 2 {
			t.Errorf("solo los @N ya exportados llevan confirmación Git: %s", b[:min(len(b), 300)])
		}
		mustContain(t, "historia", b, "@3", "@2", "@1", "A llama a x", "añade B", "creado", "editado", "/equipo/jig/comparar/@2..@3?ruta=a.go")

		b = body(e.get(t, "/equipo/jig/historia"))
		mustContain(t, "historia del proyecto", b, "@3", "@1")

		w := e.get(t, "/equipo/jig/comparar/@1..@3?ruta=a.go")
		b = body(w)
		if w.Code != 200 {
			t.Fatalf("comparar: %d %s", w.Code, b[:min(len(b), 300)])
		}
		mustContain(t, "comparar", b, "@1", "@3", "/equipo/jig/diff-rango/@1..@3?ruta=a.go", "Cambios incluidos")
		if w := e.get(t, "/equipo/jig/comparar/@1..x"); w.Code != http.StatusBadRequest {
			t.Errorf("rango inválido: %d", w.Code)
		}
		w = e.get(t, "/equipo/jig/diff-rango/@1..@3?ruta=a.go")
		if w.Code != 200 || !strings.Contains(body(w), `"path":"a.go"`) {
			t.Errorf("json del rango: %d", w.Code)
		}
		w = e.get(t, "/equipo/jig/comparar?de=@2&a=@3&ruta=a.go")
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/comparar/@2..@3?ruta=a.go" {
			t.Errorf("formulario de comparar: %d %q", w.Code, w.Header().Get("Location"))
		}
		w = e.get(t, "/equipo/jig/ir?ref=@2&ruta=a.go")
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/archivo/@2/a.go" {
			t.Errorf("ir a @2: %d %q", w.Code, w.Header().Get("Location"))
		}
		w = e.get(t, "/equipo/jig/ir?ref=punta")
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/arbol/" {
			t.Errorf("ir a la punta: %d %q", w.Code, w.Header().Get("Location"))
		}
	})
}

func TestCodeSearchAndPalette(t *testing.T) {
	eachJigd(t, func(t *testing.T, e *env) {
		b := body(e.get(t, "/equipo/jig/buscar?q=func"))
		mustContain(t, "búsqueda", b, "Código", "a.go", "#L3-L4", "luis", "Por significado")

		// filtros: una ruta que no coincide deja el código vacío
		b = body(e.get(t, "/equipo/jig/buscar?q=func+ruta:*.rs"))
		if strings.Contains(b, "#L3-L4") {
			t.Error("ruta:*.rs no debe dejar pasar a.go")
		}
		// agente: solo lo último que tocó luis
		b = body(e.get(t, "/equipo/jig/buscar?q=func+agente:ana"))
		if strings.Contains(b, "#L3-L4") {
			t.Error("a.go lo tocó por última vez luis, no ana")
		}
		b = body(e.get(t, "/equipo/jig/buscar?q=func+agente:luis"))
		mustContain(t, "agente:luis", b, "#L3-L4")
		b = body(e.get(t, "/equipo/jig/buscar?q=etiqueta:no-existe"))
		mustContain(t, "etiqueta desconocida", b, "No existe la etiqueta")

		w := e.get(t, "/paleta?en=equipo/jig&q=a.go")
		var pal struct {
			G []struct {
				K string `json:"k"`
				N []struct {
					T string `json:"t"`
					H string `json:"h"`
				} `json:"n"`
			} `json:"g"`
		}
		if err := json.Unmarshal([]byte(body(w)), &pal); err != nil || w.Code != 200 {
			t.Fatalf("paleta: %d %v", w.Code, err)
		}
		found := false
		for _, g := range pal.G {
			for _, n := range g.N {
				if g.K == "archivos" && n.T == "a.go" && n.H == "/equipo/jig/archivo/a.go" {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("la paleta no encontró a.go: %s", body(w))
		}
		// sin texto: cambios recientes, agentes y tareas; con @N: saltos
		b = body(e.get(t, "/paleta?en=equipo/jig&q="))
		mustContain(t, "paleta vacía", b, "Cambios recientes", "Agentes", "luis")
		b = body(e.get(t, "/paleta?en=equipo/jig&q=%402"))
		mustContain(t, "paleta @2", b, "/equipo/jig/cambio/2", "Código en @2")
	})
}
