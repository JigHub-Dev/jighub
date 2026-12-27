package web_test

import (
	"context"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// La web marca con «↶» lo que devolvió una reversión, en principal y en un tronco de versión.
func TestLaWebMarcaLoRevertidoTambienEnUnTronco(t *testing.T) {
	jd := jigdtest.Start(t)
	file := func(iva string) map[string]string { return map[string]string{"a.go": "uno\niva = " + iva + "\ntres\n"} }
	jd.Create("demo", map[string]string{"README.md": "# demo\n"})
	jd.Land("demo", "", "pone el iva", file("19"))
	broke := jd.Land("demo", "", "baja el iva", file("5"))
	jd.Call("revert", map[string]any{"project": "demo", "tx": broke, "motive": "mejor no", "agent": "leo"})
	jd.Call("trunk_create", map[string]any{"project": "demo", "name": "v1", "purpose": "prueba"})
	raised := jd.Land("demo", "v1", "sube el iva", file("21"))
	jd.Call("revert", map[string]any{"project": "demo", "trunk": "v1", "tx": raised, "motive": "en v1 no", "agent": "leo"})

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(jd.Socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)

	for _, url := range []string{"/equipo/demo/archivo/a.go", "/equipo/demo/archivo/v1@tip/a.go"} {
		mustContain(t, url, body(e.get(t, url)), ">↶</span>")
	}
}
