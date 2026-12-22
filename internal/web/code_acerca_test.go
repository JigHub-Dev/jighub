package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// acercaArchivo es un archivo del jigd de juguete del panel «Acerca de»: nace en un @N y puede cambiar en otros.
type acercaArchivo struct {
	nace    int
	cambios []int // @N posteriores que lo modificaron
	tam     int
	texto   string // si no, tam bytes de relleno
}

func (f acercaArchivo) contenido() string {
	if f.texto != "" {
		return f.texto
	}
	return strings.Repeat("x", f.tam)
}

func (f acercaArchivo) ultimo(tx int) int {
	u := f.nace
	for _, c := range f.cambios {
		if c <= tx && c > u {
			u = c
		}
	}
	return u
}

const licenciaMIT = `MIT License

Copyright (c) 2026 Marta Ríos & Hijos, S.L.

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`

// acercaMuestra son los archivos del tronco de juguete (3 cambios; ana @1 y @3, luis @2). Bytes por lenguaje a la punta:
// Go 800, TypeScript 300, Shell 100, Makefile 50, Templ 50 (total 1300). Lo demás no cuenta: dependencias (vendor, node_modules),
// generado (_templ.go, package-lock.json), binarios (png), documentación (md) y la licencia.
func acercaMuestra(licencia string) map[string]acercaArchivo {
	m := map[string]acercaArchivo{
		"main.go":                     {nace: 1, cambios: []int{3}, tam: 600},
		"cmd/run/otro.go":             {nace: 1, tam: 200},
		"web/app.ts":                  {nace: 2, tam: 300},
		"scripts/hacer.sh":            {nace: 2, tam: 100},
		"Makefile":                    {nace: 1, tam: 50},
		"ui/panel.templ":              {nace: 1, tam: 50},
		"ui/panel_templ.go":           {nace: 1, tam: 5000},
		"vendor/dep/dep.go":           {nace: 1, tam: 9000},
		"web/node_modules/x/index.js": {nace: 1, tam: 7000},
		"web/package-lock.json":       {nace: 1, tam: 4000},
		"img/logo.png":                {nace: 1, tam: 3000},
		"docs/notas.md":               {nace: 1, tam: 2000},
		"README.md":                   {nace: 1, texto: "# Muestra\n\nVer [main](main.go).\n"},
	}
	if licencia != "" {
		m["LICENSE"] = acercaArchivo{nace: 1, texto: licencia}
	}
	return m
}

// acercaJigd habla como el jigd de P4 con `tree` recursivo por carpetas y cuenta cuántas veces se listó cada carpeta.
func acercaJigd(t *testing.T, files map[string]acercaArchivo) (*jigd.Client, func() map[string]int) {
	t.Helper()
	dir, _ := os.MkdirTemp("", "ja")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })

	agents := map[int]string{1: "ana", 2: "luis", 3: "ana"}
	motives := map[int]string{1: "crea la muestra", 2: "añade web y scripts", 3: "main llama a x"}
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": agents[tx], "kind": map[string]any{"type": "land"}, "files": 1, "folder": "f",
			"motive": motives[tx], "task": "tarea", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778 + int64(tx)*86400000}
	}
	var mu sync.Mutex
	listados := map[string]int{}

	entradas := func(tx int, dir string) ([]map[string]any, bool) {
		prefix := ""
		if dir != "" {
			prefix = dir + "/"
		}
		seen := map[string]map[string]any{}
		found := dir == ""
		for p, f := range files {
			if f.nace > tx || !strings.HasPrefix(p, prefix) {
				continue
			}
			found = true
			rest := strings.TrimPrefix(p, prefix)
			name, sub, isDir := strings.Cut(rest, "/")
			e, ok := seen[name]
			if !ok {
				e = map[string]any{"name": name, "path": prefix + name, "mode": "0644", "hash": nil, "last_tx": 0, "files": 0, "size": 0}
				seen[name] = e
			}
			_ = sub
			if isDir {
				e["kind"] = "dir"
				e["files"] = e["files"].(int) + 1
			} else {
				e["kind"], e["hash"] = "file", "h"+p
			}
			e["size"] = e["size"].(int) + len(f.contenido())
			if u := f.ultimo(tx); u > e["last_tx"].(int) {
				e["last_tx"] = u
			}
		}
		out := make([]map[string]any, 0, len(seen))
		for _, e := range seen {
			out = append(out, e)
		}
		sort.Slice(out, func(i, j int) bool { return out[i]["name"].(string) < out[j]["name"].(string) })
		return out, found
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
				"time_unix_ms": r["time_unix_ms"], "files": 1, "links": map[string]any{"in": []any{}, "out": []any{}},
				"agent_says": map[string]any{"motive": r["motive"]}, "server_saw": map[string]any{"batch_size": 1}, "changes": []any{}}, nil
		case "cat":
			if tx == 0 {
				tx = 3
			}
			p, _ := args["path"].(string)
			if p == "" || p == "." {
				return map[string]any{"tx": tx, "path": p, "kind": "dir"}, nil
			}
			f, ok := files[p]
			if !ok || f.nace > tx {
				if es, found := entradas(tx, p); found && len(es) > 0 {
					return map[string]any{"tx": tx, "path": p, "kind": "dir"}, nil
				}
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			c := f.contenido()
			info := map[string]any{"tx": tx, "path": p, "kind": "file", "size": len(c), "hash": "h" + p + strconv.Itoa(f.ultimo(tx)), "mode": "0644"}
			if args["inline"] == true {
				off, ln := int(num(args["offset"])), int(num(args["length"]))
				off = min(off, len(c))
				end := min(off+ln, len(c))
				info["content"], info["encoding"], info["offset"], info["length"], info["eof"] = c[off:end], "utf8", off, end-off, end == len(c)
			}
			return info, nil
		case "tree":
			if tx == 0 {
				tx = 3
			}
			p, _ := args["path"].(string)
			es, found := entradas(tx, p)
			if !found || (p != "" && len(es) == 0) {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			mu.Lock()
			listados[p+"@"+strconv.Itoa(tx)]++
			mu.Unlock()
			return map[string]any{"project": "jig", "tx": tx, "path": p, "entries": es}, nil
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
	return jigd.New(sock), func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]int{}
		for k, v := range listados {
			out[k] = v
		}
		return out
	}
}

func newAcercaEnv(t *testing.T, files map[string]acercaArchivo) (*env, func() map[string]int) {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	jd, listados := acercaJigd(t, files)
	srv, err := web.New(context.Background(), cfg, pool, jd)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{h: srv.Handler(), service: svc, q: q}
	e.login(t)
	return e, listados
}

func TestAcercaPanelDeLaPortada(t *testing.T) {
	e, listados := newAcercaEnv(t, acercaMuestra(licenciaMIT))
	w := e.get(t, "/equipo/jig/")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("portada: %d %s", w.Code, b[:min(len(b), 300)])
	}
	// licencia: MIT con otro titular y otra fecha, enlazada a su archivo
	mustContain(t, "licencia", b, "Acerca de", `class="acerca-chip" href="/equipo/jig/archivo/LICENSE"`, "<span>MIT</span>", "Licencia MIT")
	// actividad: 3 cambios, del @1 al @3
	mustContain(t, "actividad", b, `<dt>Cambios</dt>`, `href="/equipo/jig/tronco">3</a>`, `href="/equipo/jig/cambio/1"`, `href="/equipo/jig/cambio/3"`, "<dt>Desde</dt>", "<dt>Hasta</dt>")
	// agentes: ana (2 cambios, último @3) antes que luis (1, @2), con enlace a su trabajo en el tronco
	mustContain(t, "agentes", b, "Quién más aportó", `href="/equipo/jig/tronco?agente=ana"`, "2 cambios", `href="/equipo/jig/tronco?agente=luis"`, "1 cambio")
	if strings.Index(b, "agente=ana") > strings.Index(b, "agente=luis") {
		t.Error("ana (2 cambios) debe ir antes que luis (1)")
	}
	// en la portada los lenguajes llegan calculados o pidiéndose solos
	if !strings.Contains(b, `id="acerca-lenguajes"`) {
		t.Errorf("falta el bloque de lenguajes")
	}

	// el fragmento de lenguajes espera al cálculo y devuelve el reparto por bytes, sin lo excluido
	w = e.get(t, "/equipo/jig/acerca/lenguajes?tx=3")
	b = body(w)
	if w.Code != 200 {
		t.Fatalf("lenguajes: %d %s", w.Code, b[:min(len(b), 300)])
	}
	mustContain(t, "lenguajes", b, `aria-label="Lenguajes: Go 61,5 %, TypeScript 23,1 %, Shell 7,7 %, Makefile 3,8 %, Templ 3,8 %"`,
		`<span class="lg-nombre">Go</span>`, "61,5 %", "23,1 %", "7,7 %")
	for _, fuera := range []string{"JavaScript", "Markdown", "JSON", "Otros", "PNG"} {
		if strings.Contains(b, fuera) {
			t.Errorf("%s no debería contarse: %s", fuera, b)
		}
	}
	// la barra no depende solo del color: el segundo y el tercero llevan trama
	mustContain(t, "tramas", b, `fill="url(#lg-rayas)"`, `fill="url(#lg-puntos)"`)

	if w := e.get(t, "/equipo/jig/acerca/lenguajes?tx=99"); w.Code != 404 {
		t.Errorf("tx futuro: %d", w.Code)
	}

	// recalcular otro @N solo vuelve a listar las carpetas que cambiaron: raíz y nada más (main.go es de la raíz)
	antes := len(listados())
	_ = body(e.get(t, "/equipo/jig/acerca/lenguajes?tx=2"))
	l := listados()
	for k := range l {
		if strings.HasSuffix(k, "@2") && k != "@2" && k != "cmd@2" && k != "cmd/run@2" && !strings.HasPrefix(k, "ui@") && k != "scripts@2" && k != "web@2" {
			t.Errorf("listó de más a @2: %s", k)
		}
	}
	if len(l) <= antes {
		t.Errorf("tx=2 no listó nada (%v)", l)
	}
	// y @3 no se listó dos veces
	for k, n := range l {
		if strings.HasSuffix(k, "@3") && n > 1 {
			t.Errorf("%s se listó %d veces", k, n)
		}
	}
	// pedirlo otra vez no cuesta ni una llamada más
	total := 0
	for _, n := range l {
		total += n
	}
	_ = body(e.get(t, "/equipo/jig/acerca/lenguajes?tx=3"))
	_ = body(e.get(t, "/equipo/jig/acerca/lenguajes?tx=2"))
	total2 := 0
	for _, n := range listados() {
		total2 += n
	}
	if total2 != total {
		t.Errorf("repetir debía salir de memoria: %d llamadas a tree antes, %d después", total, total2)
	}
	// en una carpeta no hay panel (esta petición sí lista carpetas: va al final para no mezclarse con la cuenta de arriba)
	if strings.Contains(body(e.get(t, "/equipo/jig/arbol/web")), "Acerca de") {
		t.Error("las subcarpetas no llevan «Acerca de»")
	}
}

func TestAcercaSinLicenciaYLicenciaPropia(t *testing.T) {
	e, _ := newAcercaEnv(t, acercaMuestra(""))
	b := body(e.get(t, "/equipo/jig/"))
	mustContain(t, "sin licencia", b, "<b>Sin licencia</b>", "No hay un archivo de licencia en la raíz")
	if strings.Contains(b, "acerca-chip") {
		t.Error("sin archivo no hay chip")
	}

	e, _ = newAcercaEnv(t, acercaMuestra("Todos los derechos reservados. Queda prohibida la copia de este software sin permiso escrito de la empresa titular."))
	b = body(e.get(t, "/equipo/jig/"))
	mustContain(t, "propia", b, "<span>personalizada</span>", "No coincide con ninguna licencia conocida")

	e, _ = newAcercaEnv(t, acercaMuestra(strings.Replace(licenciaMIT, "IN NO EVENT SHALL THE", "Nada de lo anterior obliga a los autores a dar soporte. IN NO EVENT SHALL THE", 1)+"\nCláusula adicional: no se puede usar este software con fines militares ni en productos que compitan con los de los autores.\n"))
	b = body(e.get(t, "/equipo/jig/"))
	if !strings.Contains(b, "<span>MIT</span>") && !strings.Contains(b, "<span>parecida a MIT</span>") {
		t.Errorf("una MIT con cláusulas añadidas debe seguir leyéndose como MIT o parecida a MIT:\n%s", b[:min(len(b), 2000)])
	}
}
