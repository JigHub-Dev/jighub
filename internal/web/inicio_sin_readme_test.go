package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Con un jigd de usar y tirar: sin README la raíz es el código y no hay pestaña Inicio; al entrar un README vuelve la
// portada y al borrarlo se va otra vez. Sin ningún archivo salen los primeros pasos.
func TestPortadaSegunHayaREADME(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("demo", map[string]string{"main.go": "package main\n"})
	jd.Import("vacio", map[string]string{})
	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public'`); err != nil {
		t.Fatal(err)
	}
	owner := e.cookie

	const add = "Añade un README para presentar el proyecto"
	tabInicio := func(b string) bool { return strings.Contains(b, `<span data-t="Inicio">`) }
	sinREADME := func(when string) {
		t.Helper()
		b := expect(t, e.get(t, "/equipo/demo/"), 200, `class="caja cod-lista"`, "cod-barra", "cod-cab", "Acerca de", "main.go", add,
			`href="/equipo/demo/crear/?readme=1"`, `href="/equipo/demo/"`)
		if tabInicio(b) || strings.Contains(b, "Falta el README") || strings.Contains(b, `href="/equipo/demo/arbol/"`) {
			t.Errorf("%s: sin Inicio y con Código en la raíz", when)
		}
		if w := e.get(t, "/equipo/demo/arbol/"); w.Code != http.StatusFound || w.Header().Get("Location") != "/equipo/demo/" {
			t.Errorf("%s: /arbol/ lleva a la raíz, dio %d %s", when, w.Code, w.Header().Get("Location"))
		}
		expect(t, e.get(t, "/equipo/demo/arbol/@1"), 200, `class="caja cod-lista"`)
		e.cookie = nil
		if b := expect(t, e.get(t, "/equipo/demo/"), 200, `class="caja cod-lista"`, `rel="canonical" href="http://localhost:8080/equipo/demo/"`); strings.Contains(b, add) {
			t.Errorf("%s: quien no puede editar no ve la línea", when)
		}
		e.cookie = owner
	}

	sinREADME("al empezar")
	if b := body(e.get(t, "/equipo/demo/crear/?readme=1")); !strings.Contains(b, `value="README.md"`) || !strings.Contains(b, `name="plantilla" value="biblioteca"`) || strings.Contains(b, `data-plantillas hidden`) {
		t.Error("el editor abre con README.md y las plantillas a elegir")
	}

	jd.Land("demo", "", "entra el README", map[string]string{"README.md": "# Demo\n\nPresentación.\n"})
	time.Sleep(3200 * time.Millisecond) // el estado del tronco se reutiliza 3 s
	b := expect(t, e.get(t, "/equipo/demo/"), 200, "Presentación.", `class="inicio-readme"`, `href="/equipo/demo/arbol/"`)
	if !tabInicio(b) || strings.Contains(b, "cod-barra") || strings.Contains(b, add) {
		t.Error("con README vuelve Inicio")
	}
	expect(t, e.get(t, "/equipo/demo/arbol/"), 200, `class="caja cod-lista"`)

	var started struct{ Folder, Path string }
	if err := json.Unmarshal(jd.Call("start", map[string]any{"project": "demo", "task": "quita el README", "agent": "prueba"}), &started); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(started.Path, "README.md")); err != nil {
		t.Fatal(err)
	}
	jd.Call("land", map[string]any{"folder": started.Folder, "agent": "prueba", "motive": "quita el README"})
	jd.Call("release", map[string]any{"folder": started.Folder, "agent": "prueba"})
	time.Sleep(3200 * time.Millisecond)
	sinREADME("al borrarlo")

	empty := expect(t, e.get(t, "/equipo/vacio/"), 200, "Primeros pasos en vacio")
	if tabInicio(empty) {
		t.Error("un proyecto vacío no tiene Inicio")
	}
}
