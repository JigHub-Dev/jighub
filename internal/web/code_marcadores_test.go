package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web"
)

// marcasToy son los marcadores del jigd de juguete: `verde` (@1), `produccion` (móvil, en el @N de prod) y `v1.0` (fijo, @1).
// `verde-completo` todavía no apunta a nada. En el tronco `v1`, `produccion` apunta a @2.
type marcasToy struct {
	tip  int
	prod atomic.Uint64
}

func (m *marcasToy) result(trunk string) map[string]any {
	prod := m.prod.Load()
	if trunk == "v1" {
		prod = 2
	}
	mark := func(name, kind string, tx uint64) map[string]any {
		return map[string]any{"name": name, "kind": kind, "tx": tx, "reason": "r", "created_by": "ana", "created_ms": 1797865682778, "protected": false}
	}
	return map[string]any{"project": "jig", "tip": m.tip,
		"reserved": []any{map[string]any{"name": "verde", "tx": 1}, map[string]any{"name": "verde-completo", "tx": nil}, map[string]any{"name": "punta", "tx": m.tip}},
		"markers":  []any{mark("produccion", "moving", prod), mark("v1.0", "fixed", 1)}, "deleted": []any{}}
}

// marcasJigd contesta `markers` y reenvía todo lo demás a otro jigd de juguete (el de Código, el de descargas o el de troncos).
func marcasJigd(t *testing.T, base *jigd.Client, toy *marcasToy) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jm")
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
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				var req struct {
					ID   string
					Op   string
					Args map[string]any
				}
				_ = json.Unmarshal(line, &req)
				resp := map[string]any{"id": req.ID, "ok": true}
				if req.Op == "markers" {
					trunk, _ := req.Args["trunk"].(string)
					resp["result"] = toy.result(trunk)
				} else {
					var raw json.RawMessage
					if err := base.Call(context.Background(), req.Op, req.Args, &raw); err != nil {
						e := &jigd.Error{Code: "Unknown", Message: err.Error()}
						errors.As(err, &e)
						resp["ok"], resp["error"] = false, map[string]any{"code": e.Code, "message": e.Message}
					} else {
						resp["result"] = raw
					}
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

func newMarcasEnv(t *testing.T, base *jigd.Client, toy *marcasToy) *env {
	t.Helper()
	pool := dbtest.Pool(t)
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(context.Background(), cfg, pool, marcasJigd(t, base, toy))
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

// getIfNone pide path con If-None-Match.
func (e *env) getIfNone(t *testing.T, path, etag string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "http://localhost:8080"+path, nil)
	r.AddCookie(e.cookie)
	r.Header.Set("If-None-Match", etag)
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	return w
}

func TestDescargaDesdeUnMarcador(t *testing.T) {
	toy := &marcasToy{tip: 2}
	toy.prod.Store(1)
	e := newMarcasEnv(t, newDlJigd(t).client, toy)

	const movil, fijo = "no-store", "private, no-store" // proyecto privado: el navegador no guarda nada (privados.go)
	for _, c := range []struct {
		url, prefix, only, cache string
		tx                       int
	}{
		{"/equipo/jig/descargar/produccion.zip", "jig-produccion-@1", "", movil, 1},
		{"/equipo/jig/descargar/v1.0.tar.gz", "jig-v1.0-@1", "", fijo, 1},
		{"/equipo/jig/descargar/verde.zip", "jig-verde-@1", "", movil, 1},
		{"/equipo/jig/descargar/produccion.zip?ruta=src", "jig-src-produccion-@1", "src", movil, 1},
	} {
		w := e.get(t, c.url)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", c.url, w.Code, body(w))
		}
		var names []string
		var got map[string]dlEntry
		ext := "zip"
		if strings.Contains(c.url, ".tar.gz") {
			ext = "tar.gz"
			names, got = readTarGz(t, w.Body.Bytes())
		} else {
			names, got = readZip(t, w.Body.Bytes())
		}
		dlCompare(t, c.url, names, got, dlWant(c.prefix, c.tx, c.only))
		h := w.Header()
		if cd := h.Get("Content-Disposition"); !strings.Contains(cd, c.prefix+"."+ext) {
			t.Errorf("%s: Content-Disposition = %q, quería %q", c.url, cd, c.prefix+"."+ext)
		}
		if h.Get("Cache-Control") != c.cache || h.Get("ETag") == "" {
			t.Errorf("%s: caché %q (ETag %q), quería %q", c.url, h.Get("Cache-Control"), h.Get("ETag"), c.cache)
		}
	}

	// El marcador móvil se revalida: mientras no se mueva, 304; al moverlo, el archivo del nuevo @N.
	etag := e.get(t, "/equipo/jig/descargar/produccion.zip").Header().Get("ETag")
	if w := e.getIfNone(t, "/equipo/jig/descargar/produccion.zip", etag); w.Code != http.StatusNotModified || w.Header().Get("Cache-Control") != movil {
		t.Errorf("sin mover: %d %q", w.Code, w.Header().Get("Cache-Control"))
	}
	toy.prod.Store(2)
	w := e.getIfNone(t, "/equipo/jig/descargar/produccion.zip", etag)
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Disposition"), "jig-produccion-@2.zip") {
		t.Errorf("movido a @2: %d %v", w.Code, w.Header())
	}

	for _, c := range []struct {
		url   string
		wants []string
	}{
		{"/equipo/jig/descargar/nada.zip", []string{"No hay un marcador @nada", "@produccion", "@v1.0"}},
		{"/equipo/jig/descargar/verde-completo.tar.gz", []string{"@verde-completo todavía no apunta a ningún cambio"}},
		{"/equipo/jig/descargar/@produccion.zip", nil}, // en la descarga el marcador va sin arroba
		{"/equipo/jig/descargar/Produccion.zip", nil},
		{"/equipo/jig/marcadores/produccion/descargar.zip", nil}, // la ruta anterior ya no existe
	} {
		w := e.get(t, c.url)
		if w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, quería 404", c.url, w.Code)
		}
		mustContain(t, c.url, body(w), c.wants...)
	}
}

func TestCodigoEnUnMarcadorRedirigeAlCambio(t *testing.T) {
	toy := &marcasToy{tip: 3}
	toy.prod.Store(2)
	e := newMarcasEnv(t, codeJigd(t), toy)

	for _, c := range []struct {
		url, to string
		code    int
		movil   bool
	}{
		{"/equipo/jig/arbol/@produccion", "/equipo/jig/arbol/@2", http.StatusFound, true},
		{"/equipo/jig/archivo/@produccion/a.go?fuente=1", "/equipo/jig/archivo/@2/a.go?fuente=1", http.StatusFound, true},
		{"/equipo/jig/archivo/@v1.0/a.go", "/equipo/jig/archivo/@1/a.go", http.StatusFound, false},
		{"/equipo/jig/crudo/@verde/a.go", "/equipo/jig/crudo/@1/a.go", http.StatusFound, true},
		{"/equipo/jig/arbol-lateral/@produccion", "/equipo/jig/arbol-lateral/@2", http.StatusFound, true},
		{"/equipo/jig/arbol/@punta", "/equipo/jig/arbol/", http.StatusFound, true},
		{"/equipo/jig/archivo/@punta/a.go", "/equipo/jig/archivo/a.go", http.StatusFound, true},
		{"/equipo/jig/ir?ref=produccion&ruta=a.go", "/equipo/jig/archivo/@2/a.go", http.StatusSeeOther, false},
		{"/equipo/jig/ir?ref=%40produccion&ruta=a.go", "/equipo/jig/archivo/@2/a.go", http.StatusSeeOther, false},
		{"/equipo/jig/ir?ref=v1.0", "/equipo/jig/arbol/@1", http.StatusSeeOther, false},
		{"/equipo/jig/ir?ref=PRODUCCION", "/equipo/jig/arbol/@2", http.StatusSeeOther, false},
		{"/equipo/jig/ir?ref=%40punta&ruta=a.go", "/equipo/jig/archivo/a.go", http.StatusSeeOther, false},
	} {
		w := e.get(t, c.url)
		if w.Code != c.code || w.Header().Get("Location") != c.to {
			t.Errorf("%s: %d %q, quería %d %q", c.url, w.Code, w.Header().Get("Location"), c.code, c.to)
		}
		if c.movil && w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: la redirección de un marcador que se mueve no se guarda: %q", c.url, w.Header().Get("Cache-Control"))
		}
	}

	for _, c := range []struct {
		url   string
		code  int
		wants []string
	}{
		{"/equipo/jig/arbol/@nada", http.StatusNotFound, []string{"No hay un marcador @nada", "@produccion"}},
		{"/equipo/jig/archivo/@nada/a.go", http.StatusNotFound, []string{"No hay un marcador @nada"}},
		{"/equipo/jig/arbol/@verde-completo", http.StatusNotFound, []string{"todavía no apunta a ningún cambio"}},
		{"/equipo/jig/ir?ref=nada", http.StatusNotFound, []string{"No hay un marcador @nada"}},
		{"/equipo/jig/ir?ref=dos+palabras", http.StatusBadRequest, []string{"Eso no es un @N ni un marcador"}},
	} {
		w := e.get(t, c.url)
		if w.Code != c.code {
			t.Errorf("%s: %d, quería %d", c.url, w.Code, c.code)
		}
		mustContain(t, c.url, body(w), c.wants...)
	}
	mustContain(t, "barra", body(e.get(t, "/equipo/jig/arbol/@2")), `placeholder="@35 o marcador"`)
}

func TestIrAUnMarcadorDeOtroTronco(t *testing.T) {
	toy := &marcasToy{tip: 3}
	toy.prod.Store(1)
	e := newMarcasEnv(t, trunkJigd(t), toy)
	w := e.get(t, "/equipo/jig/ir?ref=%40produccion&tronco=v1&ruta=a.go")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/archivo/v1@2/a.go" {
		t.Errorf("marcador de v1: %d %q", w.Code, w.Header().Get("Location"))
	}
}

func TestArchivoOfreceModoAncho(t *testing.T) {
	e := newCodeEnv(t)
	b := body(e.get(t, "/equipo/jig/archivo/a.go"))
	mustContain(t, "barra del archivo", b, "pagina-archivo", "data-ajuste-conmutar", "data-ancho-conmutar", "Modo ancho")
}
