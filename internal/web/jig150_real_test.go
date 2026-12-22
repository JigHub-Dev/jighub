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

// seedJig150 deja en un jigd real un incidente ya arreglado y otro descartado.
func seedJig150(t *testing.T, jd *jigdtest.Server) {
	t.Helper()
	jd.Create("jig", map[string]string{"jig.toml": "[verify]\nenabled = true\nmode = \"manual\"\nauto_revert = false\ncommand = \"sh -c 'test ! -e BAD'\"\ntimeout_s = 60\nmin_pause_s = 1\n", "a.txt": "a\n"})
	jd.StartRunner()

	// #1: se rompe y se arregla.
	jd.Land("jig", "", "rompe el cobro", map[string]string{"BAD": "x\n"})
	jd.Verify("jig", "")
	jd.Delete("jig", "quita BAD", "BAD")
	jd.Verify("jig", "")

	// #2: se rompe y alguien lo descarta.
	jd.Land("jig", "", "rompe otra vez", map[string]string{"BAD": "y\n"})
	jd.Verify("jig", "")
	jd.Call("verify_dismiss", map[string]any{"project": "jig", "incident": 2, "reason": "falso positivo", "agent": "carmen"})
}

// Contra un jigd real: el incidente cerrado conserva culpable y sospechosos, y el descartado dice quién y por qué.
func TestJig150AgainstRealJigd(t *testing.T) {
	jd := jigdtest.Start(t, jigdtest.Runner())
	seedJig150(t, jd)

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

	list := body(e.get(t, "/equipo/jig/incidentes"))
	mustContain(t, "lista", list, "Culpable", "descartado", "cerrado", "carmen", "jigdtest")
	closed := body(e.get(t, "/equipo/jig/incidentes/1"))
	mustContain(t, "cerrado", closed, "culpable", "rompe el cobro", "Sospechosos, del más probable al menos", "Se cerró con @")
	if strings.Contains(closed, "jig no guarda los sospechosos") || strings.Contains(closed, "No hay una reversión") {
		t.Error("el cerrado todavía habla de lo que jig no guardaba")
	}
	dis := body(e.get(t, "/equipo/jig/incidentes/2"))
	mustContain(t, "descartado", dis, "Se descartó", "Lo descartó carmen: falso positivo.", "rompe otra vez")
}
