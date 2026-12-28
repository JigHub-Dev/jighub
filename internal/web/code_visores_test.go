package web_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
	"unicode/utf8"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// onVisorInline, si está, ve cada `cat` con contenido: la ruta y cuántos bytes se piden.
var onVisorInline func(path string, length int)

// visoresJigd es un jigd de juguete con un proyecto `jig` de un solo cambio (@1) que crea todos los archivos dados.
// Habla lo justo de P4 para la vista de archivo: `cat` con inline (utf8 o base64), `show` con los cambios y lo demás vacío.
func visoresJigd(t *testing.T, files map[string][]byte) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jv")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	changes := []map[string]any{}
	for _, n := range names {
		changes = append(changes, map[string]any{"op": "add", "path": n, "size": len(files[n])})
	}
	rec := map[string]any{"tx": 1, "parent": 0, "agent": "ana", "kind": map[string]any{"type": "land"}, "files": len(files), "folder": "f",
		"motive": "crea las muestras", "task": "visores", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778}
	handler := func(op string, args map[string]any) (any, *jigd.Error) {
		switch op {
		case "ping":
			return map[string]any{"ok": true}, nil
		case "projects":
			return map[string]any{"projects": []string{"jig"}}, nil
		case "folders":
			return map[string]any{"project": "jig", "tip": 1, "folders": []any{},
				"trunk": map[string]any{"tip": 1, "green": 1, "green_full": 1, "green_scope": "full", "incident": nil, "unfull": 0, "unverified": 0, "verifying": false}}, nil
		case "verify_status":
			return map[string]any{"enabled": true, "mode": "manual", "tip": 1, "reverts": []any{}}, nil
		case "log":
			return map[string]any{"project": "jig", "tip": 1, "records": []any{rec}}, nil
		case "show":
			return map[string]any{"tx": 1, "parent": 0, "agent": "ana", "kind": rec["kind"], "motive": rec["motive"], "task": rec["task"], "folder": "f",
				"time_unix_ms": rec["time_unix_ms"], "files": len(files), "links": map[string]any{"in": []any{}, "out": []any{}},
				"agent_says": map[string]any{"motive": rec["motive"]}, "server_saw": map[string]any{"batch_size": 1}, "changes": changes}, nil
		case "diff": // solo el de un archivo, para anclar comentarios (comentar_celda_test.go)
			p, _ := args["path"].(string)
			if _, ok := files[p]; !ok {
				return map[string]any{"files": []any{}}, nil
			}
			return map[string]any{"files": []any{map[string]any{"path": p, "op": "add", "added": 1}}}, nil
		case "cat":
			p, _ := args["path"].(string)
			if p == "" || p == "." {
				return map[string]any{"tx": 1, "path": p, "kind": "dir"}, nil
			}
			b, ok := files[p]
			if !ok {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe " + p}
			}
			info := map[string]any{"tx": 1, "path": p, "kind": "file", "size": len(b), "hash": "v" + p, "mode": "0644"}
			if args["inline"] == true {
				if onVisorInline != nil {
					onVisorInline(p, int(num(args["length"])))
				}
				off := min(int(num(args["offset"])), len(b))
				end := min(off+int(num(args["length"])), len(b))
				chunk := b[off:end]
				if utf8.Valid(chunk) {
					info["content"], info["encoding"] = string(chunk), "utf8"
				} else {
					info["content_base64"], info["encoding"] = base64.StdEncoding.EncodeToString(chunk), "base64"
				}
				info["offset"], info["length"], info["eof"] = off, end-off, end == len(b)
			}
			return info, nil
		case "tree":
			if p, _ := args["path"].(string); p != "" && p != "." && !slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, p+"/") }) {
				return nil, &jigd.Error{Code: "NotFound", Message: "no existe la carpeta " + p} // como jig
			}
			entries := []map[string]any{}
			for _, n := range names {
				entries = append(entries, map[string]any{"name": n, "path": n, "kind": "file", "size": len(files[n]), "mode": "0644", "hash": "h", "last_tx": 1, "files": 0})
			}
			return map[string]any{"project": "jig", "tx": 1, "path": "", "entries": entries}, nil
		case "git_index":
			return map[string]any{"project": "jig", "from": 1, "to": 1, "tip": 1, "exported_up_to": 0, "more": false, "entries": []any{}}, nil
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

func newVisoresEnv(t *testing.T, files map[string][]byte) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, visoresJigd(t, files))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(context.Background())
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	return e
}

func mustNotContain(t *testing.T, what, got string, nots ...string) {
	t.Helper()
	for _, n := range nots {
		if strings.Contains(got, n) {
			t.Errorf("%s: no debía contener %q", what, n)
		}
	}
}

func rasters(t *testing.T) (pngB, jpgB, gifB []byte) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 40, 30))
	for x := 0; x < 40; x++ {
		for y := 0; y < 30; y++ {
			img.Set(x, y, color.RGBA{uint8(x * 6), uint8(y * 8), 120, 255})
		}
	}
	var b1, b2, b3 bytes.Buffer
	if err := png.Encode(&b1, img); err != nil {
		t.Fatal(err)
	}
	if err := jpeg.Encode(&b2, img, nil); err != nil {
		t.Fatal(err)
	}
	pal := image.NewPaletted(image.Rect(0, 0, 8, 6), color.Palette{color.Black, color.White})
	if err := gif.Encode(&b3, pal, nil); err != nil {
		t.Fatal(err)
	}
	return b1.Bytes(), b2.Bytes(), b3.Bytes()
}

func bigCSV(rows int) string {
	var b strings.Builder
	b.WriteString("n,valor,texto\n")
	for i := 1; i <= rows; i++ {
		fmt.Fprintf(&b, "%d,%d.5,fila-%d\n", i, i*2, i)
	}
	return b.String()
}

func visorFiles(t *testing.T) map[string][]byte {
	pngB, jpgB, gifB := rasters(t)
	tinyPNG := "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="
	nb := `{"nbformat": 4, "nbformat_minor": 5,
	 "metadata": {"kernelspec": {"name": "python3", "language": "python", "display_name": "Python 3"}, "language_info": {"name": "python"}},
	 "cells": [
	  {"cell_type": "markdown", "metadata": {}, "source": ["# Análisis\n", "\n", "Texto con **negrita** y <script>alert(1)</script> y [mal](javascript:alert(1))."]},
	  {"cell_type": "code", "execution_count": 3, "metadata": {}, "source": ["import math\n", "print(math.pi)"], "outputs": [
	    {"output_type": "stream", "name": "stdout", "text": ["3.14159\n"]},
	    {"output_type": "execute_result", "execution_count": 3, "metadata": {}, "data": {"text/plain": "3.14", "text/html": "<b>3.14</b>"}},
	    {"output_type": "display_data", "metadata": {}, "data": {"image/png": "` + tinyPNG + `", "text/plain": "<Figure>"}},
	    {"output_type": "display_data", "metadata": {}, "data": {"text/html": "<script>alert(2)</script><table></table>"}}
	  ]},
	  {"cell_type": "code", "execution_count": null, "metadata": {}, "source": "1/0", "outputs": [
	    {"output_type": "error", "ename": "ZeroDivisionError", "evalue": "division by zero", "traceback": ["\u001b[0;31m---------------------------\u001b[0m", "\u001b[0;31mZeroDivisionError\u001b[0m: division by zero"]}
	  ]},
	  {"cell_type": "raw", "metadata": {}, "source": "texto crudo"}
	 ]}`
	return map[string][]byte{
		"README.md":   []byte("# Muestra\n\n- [x] hecho\n- [ ] pendiente\n\n| a | b | c |\n|---|---|---|\n| 1 | 2 | 3 |\n\n```go\nfunc main() {}\n```\n\n![logo](img/logo.png)\n"),
		"tabla.csv":   []byte("nombre,nota,comentario\n\"Pérez, Ana\",9.5,\"línea uno\nlínea dos\"\nLuis,7,\"dijo \"\"hola\"\"\"\n"),
		"puntos.csv":  []byte("a;b\n1,5;2,5\n3,5;4,5\n"),
		"datos.tsv":   []byte("x\ty\n1\t2\n3\t4\n"),
		"vacio.csv":   {},
		"solo.csv":    []byte("a,b,c\n"),
		"grande.csv":  []byte(bigCSV(2500)),
		"larga.csv":   []byte("id,texto\n1," + strings.Repeat("palabra ", 100) + "\n"),
		"binario.csv": append([]byte("a,b\n1,"), 0, 0xff, 0xfe),
		"nb.ipynb":    []byte(nb),
		"vacio.ipynb": []byte(`{"cells": [], "metadata": {}, "nbformat": 4, "nbformat_minor": 5}`),
		"roto.ipynb":  []byte(`{"cells": [`),
		"v3.ipynb":    []byte(`{"nbformat": 3, "worksheets": []}`),
		"icono.svg":   []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 12"><path d="M0 0h24v12z"/></svg>`),
		"sin.svg":     []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle r="5"/></svg>`),
		"roto.svg":    []byte(`esto no es xml`),
		"datos.json":  []byte(`{"b":[1,2,{"c":"x"}],"a":true,"n":null}`),
		"min.json":    []byte(`[` + strings.TrimSuffix(strings.Repeat(`{"id":1,"v":"x"},`, 300), ",") + `]`),
		"malo.json":   []byte("{\n  \"a\": 1,\n  \"b\": ,\n}\n"),
		"vacio.json":  {},
		"foto.png":    pngB,
		"foto.jpg":    jpgB,
		"foto.gif":    gifB,
		"raro.bmp":    []byte("BM-no-es-un-bmp-valido"),
	}
}

func visorTablas(t *testing.T, e *env) {
	b := body(e.get(t, "/equipo/jig/archivo/tabla.csv"))
	mustContain(t, "csv", b, `class="tabla-datos"`, `scope="col"`, "nombre", "Pérez, Ana", "línea uno\nlínea dos", "hola", `role="region"`, `tabindex="0"`,
		`aria-label="Tabla de tabla.csv"`, "2 filas", "3 columnas", "separador: coma", `class="conmutador"`, `href="/equipo/jig/archivo/tabla.csv?fuente=1"`)
	mustContain(t, "números a la derecha", b, `<th scope="col" class="num">`, `?orden=`, `<td class="num">9.5</td>`)
	mustContain(t, "filas numeradas", b, `<th scope="row" class="tn">1</th>`, `<th scope="row" class="tn">2</th>`)
	mustNotContain(t, "csv", b, `id="L1"`)

	b = body(e.get(t, "/equipo/jig/archivo/tabla.csv?fuente=1"))
	mustContain(t, "csv código", b, `id="L1"`, `aria-current="page">Código`)

	mustContain(t, "punto y coma", body(e.get(t, "/equipo/jig/archivo/puntos.csv")), "separador: punto y coma", "1,5", "2,5")
	mustContain(t, "tsv", body(e.get(t, "/equipo/jig/archivo/datos.tsv")), "separador: tabulador", `<td class="num">4</td>`)

	b = body(e.get(t, "/equipo/jig/archivo/solo.csv"))
	mustContain(t, "solo encabezado", b, "La tabla no tiene filas", "3 columnas")

	b = body(e.get(t, "/equipo/jig/archivo/vacio.csv"))
	mustContain(t, "csv vacío", b, "No se pudo leer como tabla", "el archivo está vacío", "Se muestra el código")
	mustNotContain(t, "csv vacío", b, `class="tabla-datos"`, `aria-current="page">Vista`)
	b = body(e.get(t, "/equipo/jig/archivo/binario.csv"))
	mustContain(t, "csv binario", b, "Archivo binario")
	mustNotContain(t, "csv binario", b, `class="tabla-datos"`)

	b = body(e.get(t, "/equipo/jig/archivo/larga.csv"))
	mustContain(t, "celda larga", b, `title="palabra palabra`, "…")
	if strings.Contains(b, strings.Repeat("palabra ", 60)) && !strings.Contains(b, "title=") {
		t.Error("la celda larga debe ir recortada con el texto completo en el título")
	}
}

func visorTablaPagina(t *testing.T, e *env) {
	b := body(e.get(t, "/equipo/jig/archivo/grande.csv"))
	mustContain(t, "pág 1", b, "Filas 1 a 1\u00a0000 de 2\u00a0500", "Página 1 de 3", `rel="next"`, `href="/equipo/jig/archivo/grande.csv?pagina=2"`, "fila-1000")
	mustNotContain(t, "pág 1", b, "fila-1001<", `rel="prev"`)
	b = body(e.get(t, "/equipo/jig/archivo/grande.csv?pagina=3"))
	mustContain(t, "pág 3", b, "Página 3 de 3", `rel="prev"`, "fila-2001", "fila-2500", `<th scope="row" class="tn">2500</th>`)
	mustNotContain(t, "pág 3", b, `rel="next"`, "fila-2000<")
	b = body(e.get(t, "/equipo/jig/archivo/grande.csv?pagina=99"))
	mustContain(t, "pág fuera de rango", b, "Página 3 de 3")
	b = body(e.get(t, "/equipo/jig/archivo/grande.csv?pagina=basura"))
	mustContain(t, "pág basura", b, "Página 1 de 3")
}

func visorCuaderno(t *testing.T, e *env) {
	b := body(e.get(t, "/equipo/jig/archivo/nb.ipynb"))
	mustContain(t, "notebook", b, `class="cuaderno"`, "<h1", "Análisis", "<strong>negrita</strong>", "In [3]", "In [ ]", "Out [3]", "3.14159", `class="nb-texto-salida nb-error"`,
		"ZeroDivisionError: division by zero", "texto crudo", `data:image/png;base64,iVBOR`, "4 celdas", "python", "no se muestran", "?fuente=1")
	// el código va resaltado con el lenguaje del kernel
	mustContain(t, "resaltado", b, `<span class="hl-kn">import</span>`)
	mustNotContain(t, "seguro", b, "<script>alert", "javascript:alert", "\x1b", "[0;31m")

	b = body(e.get(t, "/equipo/jig/archivo/nb.ipynb?fuente=1"))
	mustContain(t, "notebook código", b, `id="L1"`, `aria-current="page">Código`)

	b = body(e.get(t, "/equipo/jig/archivo/vacio.ipynb"))
	mustContain(t, "notebook vacío", b, "Este notebook no tiene celdas", "0 celdas")
	for n, want := range map[string]string{"roto.ipynb": "no es JSON válido", "v3.ipynb": "nbformat 3"} {
		b = body(e.get(t, "/equipo/jig/archivo/"+n))
		mustContain(t, n, b, "No se pudo leer como notebook", want, "Se muestra el código", `id="L1"`)
		mustNotContain(t, n, b, `class="cuaderno"`)
	}
}

func visorSVG(t *testing.T, e *env) {
	b := body(e.get(t, "/equipo/jig/archivo/icono.svg"))
	mustContain(t, "svg", b, `src="/equipo/jig/crudo/@1/icono.svg"`, "viewBox 0 0 24 12", "24 × 12", `width="24"`, `height="12"`, `class="conmutador"`, `imagen-svg`)
	b = body(e.get(t, "/equipo/jig/archivo/icono.svg?fuente=1"))
	mustContain(t, "svg código", b, `id="L1"`, `<span class="hl-nt">&lt;svg</span>`, `aria-current="page">Código`)
	mustNotContain(t, "svg código", b, "<img")
	b = body(e.get(t, "/equipo/jig/archivo/sin.svg"))
	mustContain(t, "sin viewBox", b, "sin viewBox", `class="sin-medidas"`)
	b = body(e.get(t, "/equipo/jig/archivo/roto.svg"))
	mustContain(t, "svg roto", b, "elemento &lt;svg&gt; legible", `id="L1"`)
	mustNotContain(t, "svg roto", b, "<img")
}

func visorJSON(t *testing.T, e *env) {
	b := body(e.get(t, "/equipo/jig/archivo/datos.json"))
	mustContain(t, "json", b, `vista-json`, "líneas formateadas", "sangría de 2", `aria-label="JSON formateado de datos.json"`, `class="conmutador"`)
	mustContain(t, "json", b, "&#34;b&#34;")
	// el orden de las claves del original se conserva y la sangría es de dos espacios
	if i, j := strings.Index(b, "&#34;b&#34;"), strings.Index(b, "&#34;a&#34;"); i < 0 || j < 0 || i > j {
		t.Errorf("el orden de las claves debe conservarse (b antes que a): %d %d", i, j)
	}
	b = body(e.get(t, "/equipo/jig/archivo/min.json"))
	mustContain(t, "json minificado", b, "1\u00a0202 líneas formateadas")
	b = body(e.get(t, "/equipo/jig/archivo/datos.json?fuente=1"))
	mustContain(t, "json código", b, `id="L1"`, `aria-current="page">Código`)
	b = body(e.get(t, "/equipo/jig/archivo/malo.json"))
	mustContain(t, "json inválido", b, "JSON inválido en la línea 3, columna 8: carácter inesperado «,»", "Se muestra el código", `id="L1"`)
	mustNotContain(t, "json inválido", b, "vista-json")
	b = body(e.get(t, "/equipo/jig/archivo/vacio.json"))
	mustContain(t, "json vacío", b, "El archivo está vacío")
}

func visorImagenes(t *testing.T, e *env) {
	b := body(e.get(t, "/equipo/jig/archivo/foto.png"))
	mustContain(t, "png", b, "PNG · 40 × 30 px", `width="40"`, `height="30"`, `src="/equipo/jig/crudo/@1/foto.png"`, "imagen-marco")
	mustContain(t, "jpg", body(e.get(t, "/equipo/jig/archivo/foto.jpg")), "JPEG · 40 × 30 px")
	mustContain(t, "gif", body(e.get(t, "/equipo/jig/archivo/foto.gif")), "GIF · 8 × 6 px")
	b = body(e.get(t, "/equipo/jig/archivo/raro.bmp"))
	mustContain(t, "bmp sin dimensiones", b, "imagen-marco", "B")
	mustNotContain(t, "bmp", b, " px")
}

func visorMarkdown(t *testing.T, e *env) {
	b := body(e.get(t, "/equipo/jig/archivo/README.md"))
	mustContain(t, "markdown", b, `type="checkbox"`, "disabled", `<table tabindex="0">`, `<pre class="codigo-md" tabindex="0"><code class="language-go">`, "task-list-item"[:0]+`class="prosa"`, `src="/equipo/jig/crudo/@1/img/logo.png"`)
}

// TestVisores crea un solo entorno (la base de pruebas tarda en prepararse) y pasa por cada visor.
func TestVisores(t *testing.T) {
	e := newVisoresEnv(t, visorFiles(t))
	for name, f := range map[string]func(*testing.T, *env){
		"Tablas":      visorTablas,
		"TablaPagina": visorTablaPagina,
		"Cuaderno":    visorCuaderno,
		"SVG":         visorSVG,
		"JSON":        visorJSON,
		"Imagenes":    visorImagenes,
		"Markdown":    visorMarkdown,
	} {
		t.Run(name, func(t *testing.T) { f(t, e) })
	}
}
