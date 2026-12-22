package web_test

import (
	"context"
	"encoding/json"
	"os"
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

// seedJig150 deja en un jigd real: un subagente que entró un cambio y dejó otro sin entrar, un incidente ya arreglado y otro
// descartado.
func seedJig150(t *testing.T, jd *jigdtest.Server) {
	t.Helper()
	jd.Import("jig", map[string]string{"jig.toml": "[verify]\nenabled = true\nmode = \"manual\"\nauto_revert = false\ncommand = \"sh -c 'test ! -e BAD'\"\ntimeout_s = 60\nmin_pause_s = 1\n\n[subagents]\nenabled = true\n", "a.txt": "a\n"})
	incidents := func() (open bool, closed int) {
		var v struct {
			Incident json.RawMessage   `json:"incident"`
			History  []json.RawMessage `json:"history"`
		}
		if err := json.Unmarshal(jd.Call("verify_status", map[string]any{"project": "jig"}), &v); err != nil {
			t.Fatal(err)
		}
		return len(v.Incident) > 0 && string(v.Incident) != "null", len(v.History)
	}
	verify := func(done func() bool) {
		jd.Call("verify_now", map[string]any{"project": "jig", "full": true})
		for i := 0; i < 200; i++ {
			if done() {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatal("el verificador no llegó a lo esperado")
	}
	var parent, child struct{ Folder, Path string }
	_ = json.Unmarshal(jd.Call("start", map[string]any{"project": "jig", "task": "ordenar el cobro", "agent": "ana"}), &parent)
	_ = json.Unmarshal(jd.Call("child", map[string]any{"action": "start", "folder": parent.Folder, "agent_path": "ana/pruebas", "agent": "ana", "agent_parent": "ana", "subtask": "escribir las pruebas del cobro"}), &child)
	jigdtest.Write(t, child.Path, map[string]string{"c.txt": "c\n"})
	jd.Call("land", map[string]any{"folder": child.Folder, "agent": "ana/pruebas", "motive": "pruebas del cobro"})
	jigdtest.Write(t, child.Path, map[string]string{"sin.txt": "x\n"})
	jd.Call("release", map[string]any{"folder": child.Folder, "agent": "ana/pruebas", "force": true})

	// #1: se rompe y se arregla.
	jd.Land("jig", "", "rompe el cobro", map[string]string{"BAD": "x\n"})
	verify(func() bool { open, _ := incidents(); return open })
	var fix struct{ Folder, Path string }
	_ = json.Unmarshal(jd.Call("start", map[string]any{"project": "jig", "task": "arreglar", "agent": "bea"}), &fix)
	if err := os.Remove(fix.Path + "/BAD"); err != nil {
		t.Fatal(err)
	}
	jd.Call("land", map[string]any{"folder": fix.Folder, "agent": "bea", "motive": "quita BAD"})
	verify(func() bool { _, n := incidents(); return n == 1 })

	// #2: se rompe y alguien lo descarta.
	jd.Land("jig", "", "rompe otra vez", map[string]string{"BAD": "y\n"})
	verify(func() bool { open, _ := incidents(); return open })
	jd.Call("verify_dismiss", map[string]any{"project": "jig", "incident": 2, "reason": "falso positivo", "agent": "carmen"})
}

// Contra un jigd real: el incidente cerrado conserva culpable y sospechosos, el descartado dice quién y por qué, y el enjambre
// enseña el subagente que terminó.
func TestJig150AgainstRealJigd(t *testing.T) {
	jd := jigdtest.Start(t)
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

	swarm := body(e.get(t, "/equipo/jig/enjambre"))
	mustContain(t, "enjambre", swarm, "Subagentes que terminaron", "ana/pruebas", "escribir las pruebas del cobro", "lo lanzó ana", "1 archivo sin entrar", "duró", "/cambio/2")
}
