package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/blame"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// Contra un jigd real: con el cambio de formato en la lista, la autoría dice quién escribió lo que se lee; sin pedirlo al revés.
// Y lo de un proyecto privado no se ve sin sesión, tampoco sin saltar.
func TestAutoriaSaltaElFormatoContraJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("demo", map[string]string{"README.md": "# demo\n"})
	alta := jd.Land("demo", "", "calcula el total", map[string]string{"a.go": "package a\n\nfunc Total(a, b int) int { return a + b }\n"})
	formato := jd.Land("demo", "", "formatea todo", map[string]string{"a.go": "package a\n\nfunc Total(a, b int) int {\n\treturn a + b\n}\n"})
	jd.Land("demo", "", "lista el formato", map[string]string{blame.IgnoreFile: "# gofmt\n@" + strconv.FormatUint(formato, 10) + "\n"})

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
	if _, err := pool.Exec(ctx, "UPDATE projects SET visibility = 'private' WHERE slug = 'demo'"); err != nil {
		t.Fatal(err)
	}

	cambio := func(tx uint64) string {
		return `class="bl-n" href="/equipo/demo/cambio/` + strconv.FormatUint(tx, 10) + `"`
	}
	b := body(e.get(t, "/equipo/demo/archivo/a.go"))
	mustContain(t, "saltando", b, "La autoría salta @"+strconv.FormatUint(formato, 10), cambio(alta), `class="bl-salto"`, "formato=ver")
	// «}» dice algo que ya estaba (la llave de la línea única), así que también pasa a quien la escribió
	if strings.Contains(b, cambio(formato)) {
		t.Error("ninguna línea debía seguir en el cambio de formato")
	}
	b = body(e.get(t, "/equipo/demo/archivo/a.go?formato=ver"))
	mustContain(t, "sin saltar", b, cambio(formato), "Autoría sin saltar")
	if strings.Contains(b, `class="bl-salto"`) {
		t.Error("sin saltar no hay líneas marcadas")
	}

	// El motivo por línea del diff salta igual: la línea que puso el formateador es de quien escribió lo que dice.
	why := body(e.get(t, "/equipo/demo/cambio/"+strconv.FormatUint(formato, 10)+"/motivo.json?archivo=a.go&linea=3&lado=nuevo"))
	mustContain(t, "motivo saltando", why, `"tx":`+strconv.FormatUint(alta, 10)+",", `"saltado":`+strconv.FormatUint(formato, 10), `"cada":true`, "calcula el total")

	for _, url := range []string{"/equipo/demo/archivo/a.go", "/equipo/demo/archivo/a.go?formato=ver"} {
		w := httptest.NewRecorder()
		e.h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://localhost:8080"+url, nil))
		if w.Code == http.StatusOK || strings.Contains(w.Body.String(), "calcula el total") {
			t.Errorf("%s sin sesión: %d", url, w.Code)
		}
	}
}
