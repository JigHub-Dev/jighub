package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Un proyecto con la verificación encendida y ningún runner: ninguna página deja creer que alguien lo va a probar.
func TestSinRunnerSeDiceEnCadaPagina(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("jig", map[string]string{"jig.toml": "[verify]\nenabled = true\nmode = \"manual\"\ncommand = \"true\"\n", "a.txt": "a\n"})
	jd.Land("jig", "", "primer cambio", map[string]string{"b.txt": "b\n"})
	socket, _ := dobleRunners(t, jd.Socket, "no_runner")

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	// El proyecto de jig se registra privado: público, para mirar también sin sesión y que sirva la insignia.
	e.get(t, "/proyectos")
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public'`); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		"/equipo/jig/tronco":              jigd.SinRunner,
		"/equipo/jig/cambio/2":            jigd.SinRunner,
		"/equipo/jig/cambio/2/pruebas":    jigd.SinRunner,
		"/equipo/jig/estado":              "sin runner",
		"/equipo/jig/estado?vista=codigo": "No hay ningún runner conectado",
		"/proyectos":                      "sin runner",
		"/equipo/jig/insignia/verde.svg":  "sin probar, sin runner",
	} {
		w := e.get(t, path)
		if b := body(w); w.Code != 200 || !strings.Contains(b, want) {
			t.Errorf("%s: %d, falta %q", path, w.Code, want)
		}
	}
	const enlace = ">Conectar una máquina</a>"
	if b := body(e.get(t, "/equipo/jig/tronco")); !strings.Contains(b, enlace) {
		t.Error("quien administra el proyecto ve el enlace")
	}
	e.cookie = nil
	if b := body(e.get(t, "/equipo/jig/tronco")); !strings.Contains(b, jigd.SinRunner) || strings.Contains(b, enlace) {
		t.Error("sin sesión se dice igual, sin enlace")
	}
}
