package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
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

// symJigd es un jigd de juguete con tres cambios para probar los símbolos:
//
//	@1 ana   crea a.go (Alfa), b.py (beta) y README.md
//	@2 ana   crea c.go (Gamma llama a Alfa)
//	@3 luis  añade Delta a a.go y borra b.py
func symJigd(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "js")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	a1 := "package a\n\nfunc Alfa() {}\n"
	a3 := "package a\n\nfunc Alfa() {}\n\n// Delta usa Alfa solo en este comentario\nfunc Delta() { Alfa() }\n"
	c2 := "package a\n\nfunc Gamma() { Alfa() }\n"
	b1 := "def beta():\n    return 1\n"
	readme := "# Hola\n"
	versions := map[int]map[string]string{
		1: {"a.go": a1, "b.py": b1, "README.md": readme, "enlace.py": ""},
		2: {"a.go": a1, "b.py": b1, "README.md": readme, "c.go": c2, "enlace.py": ""},
		3: {"a.go": a3, "c.go": c2, "README.md": readme, "enlace.py": ""},
	}
	touched := map[int][]map[string]any{
		1: {{"op": "add", "path": "a.go", "size": len(a1)}, {"op": "add", "path": "b.py", "size": len(b1)}, {"op": "add", "path": "README.md", "size": len(readme)}, {"op": "add", "path": "enlace.py", "size": 0}},
		2: {{"op": "add", "path": "c.go", "size": len(c2)}},
		3: {{"op": "modify", "path": "a.go", "size": len(a3)}, {"op": "delete", "path": "b.py", "size": 0}},
	}
	agents := map[int]string{1: "ana", 2: "ana", 3: "luis"}
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": agents[tx], "kind": map[string]any{"type": "land"}, "files": len(touched[tx]), "folder": "f",
			"motive": "cambio " + strconv.Itoa(tx), "task": "t", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778 + int64(tx)*60000}
	}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		tx := int(num(args["tx"]))
		if tx == 0 {
			tx = 3
		}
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
			path, _ := args["path"].(string)
			if path == "" || path == "." {
				return map[string]any{"tx": tx, "path": path, "kind": "dir"}, nil
			}
			content, ok := versions[tx][path]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + path}
			}
			if path == "enlace.py" { // un enlace simbólico: jig no lo entrega como archivo
				return map[string]any{"tx": tx, "path": path, "kind": "symlink", "target": "a.go"}, nil
			}
			info := map[string]any{"tx": tx, "path": path, "kind": "file", "size": len(content), "hash": "h" + strconv.Itoa(tx) + path, "mode": "0644"}
			if args["inline"] == true {
				off, ln := int(num(args["offset"])), int(num(args["length"]))
				off = min(off, len(content))
				end := min(off+ln, len(content))
				info["content"], info["encoding"], info["offset"], info["length"], info["eof"] = content[off:end], "utf8", off, end-off, end == len(content)
			}
			return info, nil
		case "tree":
			if p, _ := args["path"].(string); p != "" {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			var names []string
			for n := range versions[tx] {
				names = append(names, n)
			}
			sort.Strings(names)
			entries := []map[string]any{}
			for _, name := range names {
				content := versions[tx][name]
				last := 0
				for n := 1; n <= tx; n++ {
					for _, c := range touched[n] {
						if c["path"] == name {
							last = n
						}
					}
				}
				entries = append(entries, map[string]any{"name": name, "path": name, "kind": "file", "size": len(content), "mode": "0644", "hash": "h" + strconv.Itoa(last) + name, "last_tx": last, "files": 0})
			}
			return map[string]any{"project": "jig", "tx": tx, "path": "", "entries": entries}, nil
		case "blame":
			return nil, &jigd.Error{Code: "Unsupported", Message: "sin autoría en este juguete"}
		case "git_index":
			return map[string]any{"project": "jig", "from": 1, "to": 3, "tip": 3, "exported_up_to": 0, "more": false, "entries": []any{}}, nil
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

func newSymEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, symJigd(t))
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

func TestSymbolsPageFindsDefinitionsPerSnapshot(t *testing.T) {
	e := newSymEnv(t)
	// en la punta: Alfa y Delta están en a.go; b.py ya no existe
	w := e.get(t, "/equipo/jig/simbolos?q=alfa")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("símbolos: %d %s", w.Code, b[:min(len(b), 300)])
	}
	if strings.Contains(b, "por indexar") {
		t.Error("un enlace simbólico no debe dejar el índice incompleto: se salta")
	}
	mustContain(t, "alfa", b, "Alfa", "función", "a.go:3", `href="/equipo/jig/archivo/@3/a.go#L3"`, "func Alfa()")
	// con un nombre exacto salen también las referencias: c.go la usa (y Delta la llama en el código, no en el comentario)
	mustContain(t, "referencias", b, "Referencias", "c.go", "func Gamma() { Alfa() }", "func Delta() { Alfa() }", "definición")
	if strings.Contains(b, "solo en este comentario") {
		t.Error("las apariciones en comentarios no son referencias")
	}
	b = body(e.get(t, "/equipo/jig/simbolos?q=delta"))
	mustContain(t, "delta", b, "Delta", "a.go:6")

	// en @1 todavía no había Delta ni c.go, y b.py sí existía
	b = body(e.get(t, "/equipo/jig/simbolos?q=delta&en=@1"))
	if strings.Contains(b, "a.go:6") {
		t.Error("@1 no tiene Delta")
	}
	b = body(e.get(t, "/equipo/jig/simbolos?q=beta&en=@1"))
	mustContain(t, "beta en @1", b, "beta", "b.py:1", `href="/equipo/jig/archivo/@1/b.py#L1"`)
	b = body(e.get(t, "/equipo/jig/simbolos?q=beta"))
	if strings.Contains(b, "b.py:1") {
		t.Error("b.py se borró en @3: no debe salir en la punta")
	}
	// filtros por tipo y lenguaje, y por prefijo
	b = body(e.get(t, "/equipo/jig/simbolos?q=a&tipo=method"))
	if strings.Contains(b, "a.go:") {
		t.Error("el filtro de tipo no se aplica")
	}
	b = body(e.get(t, "/equipo/jig/simbolos?q=lfa&coincide=empieza"))
	if strings.Contains(b, "a.go:3") {
		t.Error("«empieza por» no debe hallar Alfa con «lfa»")
	}
	b = body(e.get(t, "/equipo/jig/simbolos?q=lfa&coincide=contiene&lenguaje=go"))
	mustContain(t, "contiene", b, "a.go:3")
	b = body(e.get(t, "/equipo/jig/simbolos?q=lfa&lenguaje=python"))
	if strings.Contains(b, "a.go:3") {
		t.Error("el filtro de lenguaje no se aplica")
	}
	if w := e.get(t, "/equipo/jig/simbolos?q=x&en=@99"); w.Code != http.StatusNotFound {
		t.Errorf("@99: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/simbolos"); w.Code != 200 || !strings.Contains(body(w), "Escribe el nombre") {
		t.Errorf("página vacía: %d", w.Code)
	}
}

func TestSymbolsPanelFragments(t *testing.T) {
	e := newSymEnv(t)
	b := body(e.get(t, "/equipo/jig/simbolos/definiciones?nombre=Alfa&en=@3&desde=c.go"))
	mustContain(t, "definiciones", b, `data-titulo="Definiciones de Alfa"`, `href="/equipo/jig/archivo/@3/a.go#L3"`, "a.go", "func Alfa()", "data-sim-refs=", "referencias?", "nombre=Alfa")
	// en la propia página las definiciones del mismo archivo enlazan a la línea
	b = body(e.get(t, "/equipo/jig/simbolos/definiciones?nombre=Alfa&en=@3&desde=a.go"))
	mustContain(t, "mismo archivo", b, `href="#L3"`)
	b = body(e.get(t, "/equipo/jig/simbolos/definiciones?nombre=NoExiste&en=@3"))
	mustContain(t, "sin definición", b, "No hay ninguna definición de")
	if w := e.get(t, "/equipo/jig/simbolos/definiciones?nombre=a-b"); w.Code != http.StatusBadRequest {
		t.Errorf("nombre inválido: %d", w.Code)
	}

	b = body(e.get(t, "/equipo/jig/simbolos/referencias?nombre=Alfa&en=@3&desde=c.go"))
	mustContain(t, "referencias", b, "Referencias", "c.go", "a.go", `href="#L3"`, `href="/equipo/jig/archivo/@3/a.go#L6"`, "definición", `/equipo/jig/buscar?modo=texto&amp;pal=1&amp;q=Alfa&amp;en=@3`)
	// la palabra completa: «Alf» no es referencia de Alfa
	b = body(e.get(t, "/equipo/jig/simbolos/referencias?nombre=Alf&en=@3"))
	mustContain(t, "palabra completa", b, "No encontramos otras apariciones")
	// en @1 todavía no existía c.go
	b = body(e.get(t, "/equipo/jig/simbolos/referencias?nombre=Alfa&en=@1"))
	if strings.Contains(b, "c.go") {
		t.Error("c.go no existe en @1")
	}

	b = body(e.get(t, "/equipo/jig/simbolos/archivo/@3/a.go"))
	mustContain(t, "esquema", b, "Símbolos de a.go", "Alfa", "Delta", "2 símbolos", `href="#L6"`, "data-sim-filtro")
	b = body(e.get(t, "/equipo/jig/simbolos/archivo/README.md"))
	mustContain(t, "sin lenguaje", b, "Todavía no entendemos")
	if w := e.get(t, "/equipo/jig/simbolos/archivo/@3/no-existe.go"); w.Code != 200 || !strings.Contains(body(w), "Ese archivo no existe en este @N") {
		t.Errorf("archivo inexistente: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/simbolos/archivo/@3/b.py"); w.Code != 200 || !strings.Contains(body(w), "Ese archivo no existe en este @N") {
		t.Errorf("archivo borrado: %d", w.Code)
	}
}

func TestSymbolsClickableIdentifiersAndPalette(t *testing.T) {
	e := newSymEnv(t)
	// en c.go, Alfa se define en otro archivo: es un enlace; Gamma, también (se define aquí)
	b := body(e.get(t, "/equipo/jig/archivo/c.go"))
	mustContain(t, "enlaces", b, `<a class="sim" href="/equipo/jig/simbolos?q=Alfa">`, `<a class="sim" href="/equipo/jig/simbolos?q=Gamma">`, "data-sim-abrir", `id="panel-sim"`,
		`data-esquema="/equipo/jig/simbolos/archivo/@3/c.go"`)
	if strings.Contains(b, `q=package`) || strings.Contains(b, `q=func`) {
		t.Error("las palabras reservadas no son enlaces")
	}
	// en un @N antiguo el enlace lleva el @N
	b = body(e.get(t, "/equipo/jig/archivo/@2/c.go"))
	mustContain(t, "@2", b, `<a class="sim" href="/equipo/jig/simbolos?q=Alfa&amp;en=@2">`)
	// un archivo sin lenguaje conocido no lleva panel
	b = body(e.get(t, "/equipo/jig/archivo/README.md?fuente=1"))
	if strings.Contains(b, "panel-sim") {
		t.Error("README.md no tiene símbolos")
	}

	// paleta: grupo de símbolos con texto suelto y con #
	for _, q := range []string{"gamma", "%23gam"} {
		w := e.get(t, "/paleta?en=equipo/jig&q="+q)
		var pal struct {
			G []struct {
				K string `json:"k"`
				N []struct {
					T string `json:"t"`
					S string `json:"s"`
					H string `json:"h"`
				} `json:"n"`
			} `json:"g"`
		}
		if err := json.Unmarshal([]byte(body(w)), &pal); err != nil || w.Code != 200 {
			t.Fatalf("paleta %s: %d %v", q, w.Code, err)
		}
		found := false
		for _, g := range pal.G {
			for _, n := range g.N {
				if g.K == "simbolos" && n.T == "Gamma" && n.H == "/equipo/jig/archivo/@3/c.go#L3" && strings.Contains(n.S, "función") {
					found = true
				}
			}
		}
		if !found {
			t.Errorf("la paleta no halló el símbolo con %q: %s", q, body(w))
		}
	}
}
