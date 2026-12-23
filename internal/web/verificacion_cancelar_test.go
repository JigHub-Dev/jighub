package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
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

// Contra un jigd real de usar y tirar: quien mantiene detiene una corrida en marcha; queda auditado, no cuenta como fallo y quien
// no mantiene no puede.
func TestCancelVerificationRunAgainstRealJigd(t *testing.T) {
	jd := jigdtest.Start(t, jigdtest.Runner())
	jd.Create("jig", map[string]string{"jig.toml": "[verify]\nenabled = true\nmode = \"manual\"\ncommand = \"sleep 60\"\ntimeout_s = 120\nmin_pause_s = 1\n", "a.txt": "a\n"})
	jd.Land("jig", "", "primer cambio", map[string]string{"b.txt": "b\n"})
	jd.StartRunner()

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	client := jigd.New(jd.Socket)
	srv, err := web.New(ctx, cfg, pool, client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)
	owner := e.cookie
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}

	running := func() bool {
		var v struct {
			Running json.RawMessage `json:"running"`
		}
		if err := json.Unmarshal(jd.Call("verify_status", map[string]any{"project": "jig"}), &v); err != nil {
			t.Fatal(err)
		}
		return len(v.Running) > 0 && string(v.Running) != "null"
	}
	waitRunning := func(want bool) {
		for i := 0; i < 200; i++ {
			if running() == want {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("la corrida no llegó a running=%v", want)
	}
	jd.Call("verify_now", map[string]any{"project": "jig", "full": true})
	waitRunning(true)

	const page, cancel = "/equipo/jig/verificacion", "/equipo/jig/verificacion/cancelar"
	if b := body(e.get(t, page)); !strings.Contains(b, "Sí, cancelar la corrida") || !strings.Contains(b, "No cuenta como fallo") {
		t.Fatal("quien mantiene debe ver cómo cancelar, con lo que pasa al hacerlo")
	}

	e.addUser(t, "lia", "contributor", false)
	e.cookie = e.loginAs(t, "lia")
	if b := body(e.get(t, page)); !strings.Contains(b, "Corrida") || strings.Contains(b, "cancelar la corrida") {
		t.Error("quien no mantiene ve la pantalla, sin el botón")
	}
	if w := e.post(t, cancel, url.Values{}, nil); w.Code != http.StatusForbidden {
		t.Errorf("cancelar sin mantener: %d", w.Code)
	}
	if !running() {
		t.Fatal("la corrida no debía detenerse")
	}

	e.cookie = owner
	w := e.post(t, cancel, url.Values{}, nil)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != page+"?corrida=cancelada" {
		t.Fatalf("cancelar: %d %q %s", w.Code, w.Header().Get("Location"), w.Body.String())
	}
	waitRunning(false)
	e.srv.AdvanceCacheForTest(3100 * time.Millisecond) // la copia de verify_status dura 3 s
	b := body(e.get(t, page+"?corrida=cancelada"))
	for _, want := range []string{"Corrida cancelada", "<span>cancelada</span>", "no cuenta como fallo"} {
		if !strings.Contains(b, want) {
			t.Errorf("tras cancelar falta %q", want)
		}
	}
	for _, bad := range []string{"última en rojo", "Sí, cancelar la corrida", "El tronco está roto"} {
		if strings.Contains(b, bad) {
			t.Errorf("tras cancelar no debe salir %q", bad)
		}
	}
	if n := e.cuenta(t, "select count(*) from audit_events where action = 'project.verify.cancelled'"); n != 1 {
		t.Errorf("auditoría: %d registros", n)
	}
	if w := e.post(t, cancel, url.Values{}, nil); w.Header().Get("Location") != page+"?corrida=nada" {
		t.Errorf("sin nada en marcha: %q", w.Header().Get("Location"))
	}
	if n := e.cuenta(t, "select count(*) from audit_events where action = 'project.verify.cancelled'"); n != 1 {
		t.Errorf("no cancelar nada no se audita: %d registros", n)
	}
}
