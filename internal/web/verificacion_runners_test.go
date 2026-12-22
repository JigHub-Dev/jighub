package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// dobleRunners es un jigd real con lo de P16 puesto encima: `verify_status` trae `untested` y `run_approve` se anota.
func dobleRunners(t *testing.T, real string, reason string) (socket string, approved func() map[string]any) {
	t.Helper()
	dir, err := os.MkdirTemp("", "jh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var got map[string]any
	serve := func(conn net.Conn) {
		defer conn.Close()
		line, err := bufio.NewReader(conn).ReadBytes('\n')
		if err != nil {
			return
		}
		var req struct {
			ID, Op string
			Args   map[string]any
		}
		_ = json.Unmarshal(line, &req)
		if req.Op == "run_approve" {
			mu.Lock()
			got = req.Args
			mu.Unlock()
			b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{}})
			conn.Write(append(b, '\n'))
			return
		}
		up, err := net.Dial("unix", real)
		if err != nil {
			return
		}
		defer up.Close()
		up.Write(line)
		if req.Op != "verify_status" {
			io.Copy(conn, up)
			return
		}
		answer, _ := bufio.NewReader(up).ReadBytes('\n')
		var resp map[string]any
		_ = json.Unmarshal(answer, &resp)
		if res, ok := resp["result"].(map[string]any); ok {
			if reason == "no_runner" {
				res["can_run"] = false
			}
			res["untested"] = map[string]any{"since_ms": time.Now().Add(-time.Hour).UnixMilli(), "changes": 1, "reason": reason}
		}
		b, _ := json.Marshal(resp)
		conn.Write(append(b, '\n'))
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serve(conn)
		}
	}()
	return filepath.Join(dir, "s"), func() map[string]any { mu.Lock(); defer mu.Unlock(); return got }
}

// «Sin probar» dice su motivo; aprobar manda el @N que se vio, queda auditado y solo lo hace quien puede aprobar.
func TestUntestedAndRunApproval(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Import("jig", map[string]string{"jig.toml": "[verify]\nenabled = true\nmode = \"manual\"\ncommand = \"true\"\n", "a.txt": "a\n"})
	jd.Land("jig", "", "primer cambio", map[string]string{"b.txt": "b\n"})
	socket, approved := dobleRunners(t, jd.Socket, "needs_run_approval")

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	srv, err := web.New(ctx, cfg, pool, jigd.New(socket))
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)

	const page, post = "/equipo/jig/verificacion", "/equipo/jig/verificacion/probar"
	b := body(e.get(t, page))
	mustContain(t, "sin probar", b, "esperan que alguien apruebe probarlos", "Aprobar y probar", "Sí, probar hasta @2")
	if w := e.post(t, post, url.Values{}, nil); w.Code != http.StatusBadRequest || approved() != nil {
		t.Fatalf("sin @N no se aprueba: %d %v", w.Code, approved())
	}
	if w := e.post(t, post, url.Values{"tx": {"2"}}, nil); w.Code != http.StatusSeeOther {
		t.Fatalf("aprobar: %d %s", w.Code, body(w))
	}
	a := approved()
	if a == nil || a["tx"] != float64(2) || a["trunk"] != "principal" || a["by"] == "" {
		t.Fatalf("a jig le llegó %v", a)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM audit_events WHERE action = 'project.run.approved'`); n != 1 {
		t.Errorf("auditoría: %d", n)
	}

	// Un visitante no ve el botón ni puede aprobar.
	e.cookie = nil
	if v := e.get(t, page); strings.Contains(body(v), "Aprobar y probar") {
		t.Error("sin sesión no se ofrece aprobar")
	}
}
