package web_test

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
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

// Contra un jigd real de usar y tirar: tropiezos (`cuts`, `cuts_resolve`), carpeta compartida (P14) y reversión por agente
// (`stats`).
func TestCutsSharedFolderAndStatsAgainstRealJigd(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("jig", map[string]string{"jig.toml": "[subagents]\nmode = \"shared\"\n", "src/a.go": "package a\n", "src/b.go": "package a\n"})
	tx := jd.Land("jig", "", "primer cambio", map[string]string{"src/c.go": "package a\n"})

	var started struct{ Folder, Path string }
	if err := json.Unmarshal(jd.Call("start", map[string]any{"project": "jig", "task": "dos a la vez", "agent": "sesion"}), &started); err != nil {
		t.Fatal(err)
	}
	for agent, path := range map[string]string{"sesion/ana-sub": "src/a.go", "sesion/beto-sub": "src/b.go"} {
		jigdtest.Write(t, started.Path, map[string]string{path: "package a // " + agent + "\n"})
		jd.Call("authorship", map[string]any{"folder": started.Folder, "action": "record", "agent_path": agent, "paths": []string{path}})
	}
	if _, err := jd.Request("cat", map[string]any{"project": "jig", "path": "no/existe.go", "agent": "torpe"}); err == nil {
		t.Fatal("se esperaba un error que jig anotara como tropiezo")
	}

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
	org, _ := q.GetOrgBySlug(ctx, "equipo")
	p, err := q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}

	enjambre := body(e.get(t, "/equipo/jig/enjambre"))
	for _, want := range []string{"2 agentes comparten esta carpeta", "sesion/ana-sub", "sesion/beto-sub", "/equipo/jig/enjambre/tropiezos"} {
		if !strings.Contains(enjambre, want) {
			t.Errorf("enjambre: falta %q", want)
		}
	}
	stats := body(e.get(t, "/equipo/jig/estadisticas"))
	for _, want := range []string{"Reversión por agente", "jigdtest", "no hay tasa ni tendencia que comparar"} {
		if !strings.Contains(stats, want) {
			t.Errorf("estadísticas: falta %q", want)
		}
	}

	w := e.get(t, "/equipo/jig/enjambre/tropiezos")
	b := body(w)
	m := regexp.MustCompile(`/enjambre/tropiezos/([0-9a-f]+)/resuelto`).FindStringSubmatch(b)
	if w.Code != 200 || !strings.Contains(b, "torpe") || !strings.Contains(b, "NotFound") || m == nil {
		t.Fatalf("tropiezos de quien mantiene: %d %v", w.Code, m)
	}
	resolve := "/equipo/jig/enjambre/tropiezos/" + m[1] + "/resuelto"

	// Con cuenta sin ser miembro: ni los ve ni los marca.
	owner := e.cookie
	nora, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "nora", DisplayName: "Nora"})
	if err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, nora.ID)
	if b := body(e.get(t, "/equipo/jig/enjambre/tropiezos")); strings.Contains(b, "torpe") || !strings.Contains(b, "Los tropiezos son de los miembros") {
		t.Error("quien no es miembro no ve los tropiezos")
	}
	if w := post(t, e, resolve, "tx=1"); w.Code != http.StatusForbidden {
		t.Errorf("quien no es miembro no resuelve: %d", w.Code)
	}

	e.cookie = owner
	if w := post(t, e, resolve, "tx=abc"); w.Header().Get("Location") != "/equipo/jig/enjambre/tropiezos?r=tx" {
		t.Errorf("cambio no válido: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := post(t, e, resolve, "tx=999"); w.Header().Get("Location") != "/equipo/jig/enjambre/tropiezos?r=tx" {
		t.Errorf("cambio que no existe: %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := post(t, e, resolve, "tx=%40"+strings.TrimSpace(itoa(int64(tx)))+"&nota=arreglado"); w.Header().Get("Location") != "/equipo/jig/enjambre/tropiezos?r=resuelto" {
		t.Fatalf("resolver: %d %s %s", w.Code, w.Header().Get("Location"), body(w))
	}
	cuts, _, err := client.Cuts(ctx, "jig", "resolved", "")
	if err != nil || len(cuts) != 1 || cuts[0].Resolved == nil || cuts[0].Resolved.Tx != tx {
		t.Fatalf("jig no lo anotó como resuelto: %+v %v", cuts, err)
	}
	if b := body(e.get(t, "/equipo/jig/enjambre/tropiezos")); !strings.Contains(b, "Resueltos") || !strings.Contains(b, "arreglado") {
		t.Error("el resuelto se ve con su cambio y su nota")
	}
}
