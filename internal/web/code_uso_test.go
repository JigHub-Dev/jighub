package web_test

import (
	"context"
	"net/http"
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

// Contra un jigd de usar y tirar, porque el fallo venía de cómo contesta jig de verdad: `cat` de una carpeta dice NotFound.
// La dirección de archivo de una carpeta lleva a la carpeta, no se puede crear un archivo encima de ella y lo que es texto
// con visor propio (tabla, JSON) también se edita. Y un proyecto sin archivos dice que no los tiene, no que «la carpeta está vacía».
func TestCarpetasYVisoresContraJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"dir/a.go": "package dir\n", "datos.csv": "a,b\n1,2\n", "c.json": "{}\n"})
	jd.Create("nada", map[string]string{})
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

	for _, url := range []string{"/equipo/demo/archivo/dir", "/equipo/demo/editar/dir"} {
		if w := e.get(t, url); w.Code != http.StatusSeeOther || !strings.HasSuffix(w.Header().Get("Location"), "/equipo/demo/arbol/dir") {
			t.Errorf("%s: %d %q", url, w.Code, w.Header().Get("Location"))
		}
	}
	for _, f := range []string{"datos.csv", "c.json"} {
		expect(t, e.get(t, "/equipo/demo/archivo/"+f), http.StatusOK, `href="/equipo/demo/editar/`+f+`"`)
	}
	expect(t, e.get(t, "/equipo/nada/arbol/"), http.StatusOK, "Este proyecto todavía no tiene archivos", `href="/equipo/nada/primeros-pasos"`)
}
