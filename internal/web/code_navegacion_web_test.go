package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"html"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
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

// navVersion es el contenido de un archivo a partir de un @N.
type navVersion struct {
	tx    int
	texto string
}

// navArchivos es el tronco de juguete de la navegación (3 cambios: ana @1, luis @2, ana @3). Cada archivo lista sus versiones.
var navArchivos = map[string][]navVersion{
	"README.md":                  {{1, "# Muestra\n"}},
	"solo/uno/dos/hola.go":       {{1, "package dos\n"}},
	"h1/h2/h3/h4/h5/h6/h7/f.txt": {{1, "x\n"}},
	"mixto/y.go":                 {{1, "package mixto\n"}},
	"mixto/sub/x.go":             {{1, "package sub\n"}},
	"src/a.go":                   {{1, "package a\nfunc A() {}\n"}, {2, "package a\nfunc A() {}\nfunc B() {}\n"}},
	"src/b.go":                   {{1, "package b\nvar X = 1\n"}},
	"src/nuevo.go":               {{3, "package a\nfunc C() {}\n"}},
	"pagos/cobro.go":             {{1, "package pagos\n"}, {3, "package pagos\n// cobra\n"}},
}

// navAutoria es quién escribió cada línea de cada versión (lo que calcularía jig), por ruta y @N de la versión.
var navAutoria = map[string]map[int][]int{
	"src/a.go":       {1: {1, 1}, 2: {1, 1, 2}},
	"src/b.go":       {1: {1, 1}},
	"src/nuevo.go":   {3: {3, 3}},
	"pagos/cobro.go": {1: {1}, 3: {1, 3}},
}

func navAt(vs []navVersion, tx int) (string, int, bool) {
	var texto string
	var ver int
	for _, v := range vs {
		if v.tx <= tx {
			texto, ver = v.texto, v.tx
		}
	}
	return texto, ver, ver > 0
}

// navJigd habla como el jigd de P4 con carpetas anidadas, `blame`, política de zonas y `zone_for`. Con zonas=false la política está apagada.
func navJigd(t *testing.T, zonas bool) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jn")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	agents := map[int]string{1: "ana", 2: "luis", 3: "ana"}
	motives := map[int]string{1: "crea la muestra", 2: "añade B", 3: "cobra y añade C"}
	touched := map[int][]map[string]any{}
	for p, vs := range navArchivos {
		for i, v := range vs {
			op := "modify"
			if i == 0 {
				op = "add"
			}
			touched[v.tx] = append(touched[v.tx], map[string]any{"op": op, "path": p, "size": len(v.texto)})
		}
	}
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": agents[tx], "kind": map[string]any{"type": "land"}, "files": len(touched[tx]), "folder": "f",
			"motive": motives[tx], "task": "tarea", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778 + int64(tx)*86400000}
	}

	entradas := func(tx int, dir string) ([]map[string]any, bool) {
		prefix := ""
		if dir != "" {
			prefix = dir + "/"
		}
		seen := map[string]map[string]any{}
		for p, vs := range navArchivos {
			texto, ver, ok := navAt(vs, tx)
			if !ok || !strings.HasPrefix(p, prefix) {
				continue
			}
			name, _, isDir := strings.Cut(strings.TrimPrefix(p, prefix), "/")
			e, ok := seen[name]
			if !ok {
				e = map[string]any{"name": name, "path": prefix + name, "mode": "0644", "hash": nil, "last_tx": 0, "files": 0, "size": 0}
				seen[name] = e
			}
			if isDir {
				e["kind"] = "dir"
				e["files"] = e["files"].(int) + 1
			} else {
				e["kind"], e["hash"] = "file", "h"+p+strconv.Itoa(ver)
			}
			e["size"] = e["size"].(int) + len(texto)
			if ver > e["last_tx"].(int) {
				e["last_tx"] = ver
			}
		}
		out := make([]map[string]any, 0, len(seen))
		for _, e := range seen {
			out = append(out, e)
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
		return out, len(out) > 0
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
			p, _ := args["path"].(string)
			if p == "" || p == "." {
				return map[string]any{"tx": tx, "path": p, "kind": "dir"}, nil
			}
			texto, ver, ok := navAt(navArchivos[p], tx)
			if !ok {
				if es, _ := entradas(tx, p); len(es) > 0 {
					return map[string]any{"tx": tx, "path": p, "kind": "dir"}, nil
				}
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			info := map[string]any{"tx": tx, "path": p, "kind": "file", "size": len(texto), "hash": "h" + p + strconv.Itoa(ver), "mode": "0644"}
			if args["inline"] == true {
				off, ln := int(num(args["offset"])), int(num(args["length"]))
				off = min(off, len(texto))
				end := min(off+ln, len(texto))
				info["content"], info["encoding"], info["offset"], info["length"], info["eof"] = texto[off:end], "utf8", off, end-off, end == len(texto)
			}
			return info, nil
		case "tree":
			if tx == 0 {
				tx = 3
			}
			p, _ := args["path"].(string)
			es, found := entradas(tx, p)
			if !found {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			return map[string]any{"project": "jig", "tx": tx, "path": p, "entries": es}, nil
		case "blame":
			if tx == 0 {
				tx = 3
			}
			p, _ := args["path"].(string)
			if args["follow_renames"] != true {
				return nil, &jigd.Error{Code: "InvalidArgument", Message: "falta follow_renames"}
			}
			lineTx, ok := navAutoria[p][tx]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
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
			renamed := []string{}
			if p == "src/b.go" {
				renamed = []string{"viejo.go"}
			}
			return map[string]any{"project": "jig", "path": p, "tx": tx, "content_hash": "x", "lines": len(lineTx), "ranges": ranges, "truncated": false, "follow_renames": true, "renamed_from": renamed}, nil
		case "approval_policy":
			return map[string]any{"project": "jig", "enabled": zonas, "zones": []any{map[string]any{"name": "pagos", "paths": []string{"pagos/**"}}}, "sensitive_commands": []string{}, "source": map[string]any{"file": "jig.toml", "tx": 3}}, nil
		case "zone_for":
			p, _ := args["path"].(string)
			if zonas && (p == "pagos" || strings.HasPrefix(p, "pagos/")) {
				return map[string]any{"project": "jig", "path": p, "zones": []any{map[string]any{"zone": "pagos", "rule": []string{"pagos/**"}}}, "held": true}, nil
			}
			return map[string]any{"project": "jig", "path": p, "zones": []any{}, "held": false}, nil
		case "diff":
			return map[string]any{"label": map[string]any{"kind": "range", "tx": 3, "motive": "m"}, "matching": 2, "shown": 2, "next": nil, "added": 2, "removed": 0, "files": []any{
				map[string]any{"path": "pagos/cobro.go", "op": "modify", "added": 1, "removed": 0},
				map[string]any{"path": "src/a.go", "op": "modify", "added": 1, "removed": 0}}}, nil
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

func newNavEnv(t *testing.T, zonas bool) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, navJigd(t, zonas))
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

func navNoContiene(t *testing.T, what, got string, nos ...string) {
	t.Helper()
	for _, no := range nos {
		if strings.Contains(got, no) {
			t.Errorf("%s: sobra %q", what, no)
		}
	}
}

func TestExploradorCompactaCarpetasDeUnSoloHijo(t *testing.T) {
	e := newNavEnv(t, true)
	w := e.get(t, "/equipo/jig/arbol/")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("portada: %d %s", w.Code, b[:min(len(b), 300)])
	}
	// solo/uno/dos: tres tramos, cada uno con el enlace a su carpeta; el último estira el enlace de la fila
	mustContain(t, "cadena", b,
		`class="archivo-nombre archivo-cadena"`,
		`<a class="cadena-tramo" href="/equipo/jig/arbol/solo">solo</a>`,
		`<a class="cadena-tramo" href="/equipo/jig/arbol/solo/uno">uno</a>`,
		`<a class="cadena-tramo cadena-ultimo" href="/equipo/jig/arbol/solo/uno/dos">dos</a>`)
	// con más de 6 niveles de un solo hijo la cadena se corta en el sexto
	mustContain(t, "tope", b, `<a class="cadena-tramo cadena-ultimo" href="/equipo/jig/arbol/h1/h2/h3/h4/h5/h6">h6</a>`)
	navNoContiene(t, "tope", b, `>h7</a>`)
	// una carpeta con un archivo y una carpeta, o con varios hijos, sigue como siempre
	mustContain(t, "mixto", b, `<a class="archivo-nombre" href="/equipo/jig/arbol/mixto">mixto/</a>`, `<a class="archivo-nombre" href="/equipo/jig/arbol/src">src/</a>`)
	if n := strings.Count(b, `archivo-cadena"`); n != 2 {
		t.Errorf("deben compactarse solo/uno/dos y h1…h6: %d filas compactadas", n)
	}
	// la página de la carpeta del último tramo sigue funcionando y no compacta lo que no corresponde
	w = e.get(t, "/equipo/jig/arbol/solo/uno/dos")
	if w.Code != 200 {
		t.Fatalf("carpeta: %d", w.Code)
	}
	mustContain(t, "carpeta", body(w), "hola.go")
	// un @N viejo se compacta con el contenido de ese @N: en @1 ya existía solo/uno/dos
	mustContain(t, "@1", body(e.get(t, "/equipo/jig/arbol/@1")), `href="/equipo/jig/arbol/@1/solo/uno/dos"`)
}

func TestArbolLateralVieneConElCaminoAbierto(t *testing.T) {
	e := newNavEnv(t, true)
	// la portada y las carpetas son la lista: sin árbol ni botón
	for _, ruta := range []string{"/equipo/jig/", "/equipo/jig/arbol/solo/uno/dos"} {
		navNoContiene(t, ruta, body(e.get(t, ruta)), `id="arbol-lateral"`, "data-arbol-conmutar")
	}
	b := body(e.get(t, "/equipo/jig/archivo/solo/uno/dos/hola.go"))
	mustContain(t, "panel", b, `id="arbol-lateral"`, `data-island="arbol"`, `role="tree"`, `role="treeitem"`, `data-arbol-conmutar`, `data-arbol-filtro`, `role="separator"`, `aria-controls="arbol-lateral"`)
	// el camino del archivo viene abierto y cargado; lo demás, cerrado y con la dirección de su fragmento
	for _, ruta := range []string{"solo", "solo/uno", "solo/uno/dos"} {
		if !regexp.MustCompile(`data-ruta="` + ruta + `"[^>]*aria-expanded="true"[^>]*data-cargado="1"`).MatchString(b) {
			t.Errorf("la carpeta %s debe venir abierta y cargada", ruta)
		}
	}
	mustContain(t, "cerradas", b, `data-url="/equipo/jig/arbol-lateral/src"`, `data-url="/equipo/jig/arbol-lateral/mixto"`)
	if !regexp.MustCompile(`data-ruta="src"[^>]*aria-expanded="false"`).MatchString(b) {
		t.Error("src no es del camino: viene cerrada")
	}
	// el archivo actual está marcado una sola vez, con su nivel
	if n := len(regexp.MustCompile(`data-ruta="[^"]*"[^>]*aria-current="page"`).FindAllString(b, -1)); n != 1 || !regexp.MustCompile(`data-ruta="solo/uno/dos/hola.go"[^>]*aria-current="page"`).MatchString(b) {
		t.Errorf("la ruta actual debe marcarse una vez (%d)", n)
	}
	mustContain(t, "hoja del camino", b, `aria-level="4"`)
	// en un @N viejo los enlaces del panel llevan ese @N
	b = body(e.get(t, "/equipo/jig/archivo/@1/src/a.go"))
	mustContain(t, "@1", b, `data-url="/equipo/jig/arbol-lateral/@1/mixto"`, `href="/equipo/jig/archivo/@1/src/a.go"`)
	navNoContiene(t, "@1", b, "nuevo.go") // en @1 todavía no existía
}

func TestFragmentoDelArbolLateral(t *testing.T) {
	e := newNavEnv(t, true)
	w := e.get(t, "/equipo/jig/arbol-lateral/src")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("fragmento: %d %s", w.Code, b[:min(len(b), 300)])
	}
	if strings.Contains(b, "<html") || strings.Contains(b, `id="arbol-lateral"`) {
		t.Error("el fragmento son solo los <li>")
	}
	mustContain(t, "fragmento", b, `data-ruta="src/a.go"`, `data-ruta="src/b.go"`, `data-ruta="src/nuevo.go"`, `aria-level="2"`, `href="/equipo/jig/archivo/src/nuevo.go"`)
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" { // HTML de sesión: la punta no se guarda
		t.Errorf("la punta se vuelve a pedir: %q", cc)
	}
	// con @N: ese @N, inmutable
	w = e.get(t, "/equipo/jig/arbol-lateral/@1/src")
	b = body(w)
	mustContain(t, "@1", b, `data-ruta="src/a.go"`, `href="/equipo/jig/archivo/@1/src/a.go"`)
	navNoContiene(t, "@1", b, "nuevo.go")
	if cc := w.Header().Get("Cache-Control"); cc != "private, no-store" {
		t.Errorf("un @N privado no se guarda: %q", cc)
	}
	// subcarpetas del fragmento: su dirección pide el siguiente nivel
	b = body(e.get(t, "/equipo/jig/arbol-lateral/mixto"))
	mustContain(t, "subcarpeta", b, `data-url="/equipo/jig/arbol-lateral/mixto/sub"`, `aria-expanded="false"`, `data-ruta="mixto/y.go"`)
	// la raíz
	b = body(e.get(t, "/equipo/jig/arbol-lateral/"))
	mustContain(t, "raíz", b, `data-ruta="README.md"`, `data-ruta="src"`, `aria-level="1"`)
	// una carpeta que no existe en ese @N se dice dentro del propio fragmento; un @N futuro es 404
	w = e.get(t, "/equipo/jig/arbol-lateral/@1/pagos/nada")
	if w.Code != 200 || !strings.Contains(body(w), "no existe en @1") {
		t.Errorf("carpeta que no existe: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/arbol-lateral/@99/src"); w.Code != http.StatusNotFound {
		t.Errorf("@99: %d", w.Code)
	}
	if w := e.get(t, "/equipo/jig/arbol-lateral/src/../.."); w.Code == 200 && strings.Contains(body(w), "data-ruta") {
		t.Error("una ruta con .. no debe servirse")
	}
}

// getAncho es un GET como el de un navegador que ya dijo cómo de ancha es su ventana.
func (e *env) getAncho(t *testing.T, path, ancho string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.AddCookie(e.cookie)
	r.AddCookie(&http.Cookie{Name: "jighub_pantalla", Value: ancho})
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestArbolLateralNoViajaEnPantallaEstrecha(t *testing.T) {
	e := newNavEnv(t, true)
	dentro := regexp.MustCompile(`(?s)<ul class="arbol-ul"[^>]*>(.*)</ul>(?:<noscript>.*?</noscript>)?<div class="arbol-asa"`)
	entradas := func(pagina string) string {
		m := dentro.FindStringSubmatch(pagina)
		if m == nil {
			t.Fatal("la página no trae el panel")
		}
		return m[1]
	}
	for _, c := range []struct{ pagina, pide string }{
		{"/equipo/jig/archivo/solo/uno/dos/hola.go", "/equipo/jig/arbol-lateral/@3/?actual=solo%2Funo%2Fdos%2Fhola.go&punta=1"},
		{"/equipo/jig/archivo/@1/src/a.go", "/equipo/jig/arbol-lateral/@1/?actual=src%2Fa.go"},
	} {
		w := e.getAncho(t, c.pagina, "estrecho")
		b := body(w)
		if w.Code != 200 {
			t.Fatalf("%s: %d", c.pagina, w.Code)
		}
		mustContain(t, "panel vacío", b, `id="arbol-lateral"`, `data-arbol-filtro`, `role="tree"`, `data-pide="`+html.EscapeString(c.pide)+`"`)
		navNoContiene(t, "panel vacío", b, `role="treeitem"`)
		// nada puede servir esta respuesta a otra anchura
		if cc, vary := w.Header().Get("Cache-Control"), strings.Join(w.Header().Values("Vary"), ", "); cc != "no-store" || !strings.Contains(vary, "Cookie") {
			t.Errorf("%s: Cache-Control %q, Vary %q", c.pagina, cc, vary)
		}
		// lo que se pide después es lo que pinta la página a quien no dijo su ancho, o dijo que es ancha
		entera := entradas(body(e.get(t, c.pagina)))
		if !strings.Contains(entera, `aria-current="page"`) {
			t.Fatalf("%s: la página entera no marca el archivo", c.pagina)
		}
		if ancha := entradas(body(e.getAncho(t, c.pagina, "ancho"))); ancha != entera {
			t.Errorf("%s: con la ventana ancha cambia el árbol", c.pagina)
		}
		w = e.get(t, c.pide)
		if got := body(w); w.Code != 200 || got != entera {
			t.Errorf("%s: la petición del panel (%d) no da lo que pintaba la página:\n%s\n---\n%s", c.pagina, w.Code, got, entera)
		}
	}
}

func TestAutoriaPreviaEnCadaBloque(t *testing.T) {
	e := newNavEnv(t, true)
	b := body(e.get(t, "/equipo/jig/archivo/src/a.go"))
	// líneas 1 y 2 son de @1, que creó el archivo; la 3, de @2: pregunta por lo que había antes de @2 en esa línea
	mustContain(t, "autoría previa", b,
		`href="/equipo/jig/historia-lineas/@3/src/a.go?l=3&amp;antes=2"`,
		`class="bl-prev bl-prev-no" role="img" title="Este cambio creó el archivo`)
	const previa = `title="Ver la autoría antes de este cambio` // la historia de las líneas comparte la clase bl-prev
	if n := strings.Count(b, previa) + strings.Count(b, `class="bl-prev bl-prev-no"`); n != 2 {
		t.Errorf("un enlace o su motivo por bloque (2 bloques): %d", n)
	}
	navNoContiene(t, "autoría previa", b, `@0/`)
	// la página a la que lleva existe y muestra la autoría de entonces
	w := e.get(t, "/equipo/jig/archivo/@1/src/a.go")
	if w.Code != 200 {
		t.Fatalf("@1: %d", w.Code)
	}
	mustContain(t, "@1", body(w), `id="L1"`, `class="bl-prev bl-prev-no"`)

	// un archivo creado en @3: nada anterior que ver
	b = body(e.get(t, "/equipo/jig/archivo/src/nuevo.go"))
	mustContain(t, "creado en @3", b, `class="bl-prev bl-prev-no"`, "Este cambio creó el archivo")
	navNoContiene(t, "creado en @3", b, previa)

	// el archivo de pagos cambió en @3: su bloque de @3 pregunta por lo de antes de @3
	b = body(e.get(t, "/equipo/jig/archivo/pagos/cobro.go"))
	mustContain(t, "pagos", b, `href="/equipo/jig/historia-lineas/@3/pagos/cobro.go?l=2&amp;antes=3"`)
}

func TestInsigniaDeZonaEnExploradorArchivoYComparar(t *testing.T) {
	e := newNavEnv(t, true)
	// explorador: la carpeta protegida lleva insignia con la zona, el patrón y quién decide; las demás no
	b := body(e.get(t, "/equipo/jig/arbol/"))
	mustContain(t, "fila", b, `<span class="zona-ins-t">zona protegida</span>`, "Zona protegida «pagos»", "patrones: pagos/**", "persona con permiso para aprobar")
	if n := strings.Count(b, `class="zona-ins"`); n != 1 {
		t.Errorf("solo pagos/ cae en una zona: %d insignias", n)
	}
	// dentro de la carpeta protegida lo están sus archivos, y la cabecera también lo dice
	b = body(e.get(t, "/equipo/jig/arbol/pagos"))
	if n := strings.Count(b, `class="zona-ins"`); n != 2 {
		t.Errorf("cabecera y archivo de pagos/: %d insignias", n)
	}
	mustContain(t, "carpeta", b, `<b class="zona-ins-n">pagos</b>`, "algo dentro de esta carpeta")
	// archivo: insignia en la cabecera con el nombre de la zona
	b = body(e.get(t, "/equipo/jig/archivo/pagos/cobro.go"))
	mustContain(t, "archivo", b, `<span class="zona-ins-t">zona protegida</span>`, `<b class="zona-ins-n">pagos</b>`, "esta ruta")
	navNoContiene(t, "archivo", b, "Esta ruta está en la zona protegida")
	if b := body(e.get(t, "/equipo/jig/archivo/src/a.go")); strings.Contains(b, "zona protegida") {
		t.Error("una ruta fuera de las zonas no lleva insignia")
	}
	// comparar: la franja dice qué zona tocan los archivos del rango y cuántos
	b = body(e.get(t, "/equipo/jig/comparar/@1..@3"))
	mustContain(t, "comparar", b, `class="zona-franja"`, "Toca 1 zona protegida", `<b>pagos</b>`, "1 archivo", "espera a una persona antes de entrar")
	navNoContiene(t, "comparar", b, "2 zonas")
}

func TestSinZonasNoHayInsignias(t *testing.T) {
	e := newNavEnv(t, false)
	for _, ruta := range []string{"/equipo/jig/", "/equipo/jig/arbol/pagos", "/equipo/jig/archivo/pagos/cobro.go", "/equipo/jig/comparar/@1..@3"} {
		w := e.get(t, ruta)
		if w.Code != 200 {
			t.Fatalf("%s: %d", ruta, w.Code)
		}
		if b := body(w); strings.Contains(b, "zona-ins") || strings.Contains(b, "zona-franja") || strings.Contains(b, "zona protegida") {
			t.Errorf("%s: sin política de zonas no se inventa ninguna", ruta)
		}
	}
}
