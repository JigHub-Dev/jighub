package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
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

// filasPresencia son cuatro agentes como los da P16 §4.3: sin carpeta ni fotos. Uno compila hace 50 min, uno lleva 50 min sin
// hacer nada, uno no da señal y uno acaba de actuar.
func filasPresencia() []any {
	ms := func(d time.Duration) int64 { return time.Now().Add(-d).UnixMilli() }
	row := func(id, agent string, active, seen time.Duration, running any, expired bool) map[string]any {
		return map[string]any{"id": id, "agent": agent, "task": "tarea de " + agent, "base": 1, "paths": []string{"a.txt"}, "omitted_paths": 2,
			"since_ms": ms(2 * time.Hour), "seen_ms": ms(seen), "active_ms": ms(active), "running_since_ms": running, "expired": expired}
	}
	return []any{
		row("p1", "compila", 50*time.Minute, time.Minute, ms(50*time.Minute), false),
		row("p2", "quieto", 50*time.Minute, time.Minute, nil, false),
		row("p3", "lejano", time.Hour, 40*time.Minute, nil, true),
		row("p4", "activo", time.Minute, time.Minute, nil, false),
	}
}

// dobleRespuestas es un jigd real que contesta lo que diga `over` para las operaciones que ahí estén.
func dobleRespuestas(t *testing.T, real string, over map[string]func() any) string {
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
	serve := func(conn net.Conn) {
		defer conn.Close()
		line, err := bufio.NewReader(conn).ReadBytes('\n')
		if err != nil {
			return
		}
		var req struct{ ID, Op string }
		_ = json.Unmarshal(line, &req)
		if answer, ok := over[req.Op]; ok {
			res := answer()
			out := map[string]any{"id": req.ID, "ok": true, "result": res}
			if je, failed := res.(*jigd.Error); failed {
				out = map[string]any{"id": req.ID, "ok": false, "error": map[string]any{"code": je.Code, "message": je.Message}}
			}
			b, _ := json.Marshal(out)
			conn.Write(append(b, '\n'))
			return
		}
		up, err := net.Dial("unix", real)
		if err != nil {
			return
		}
		defer up.Close()
		up.Write(line)
		io.Copy(conn, up)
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
	return filepath.Join(dir, "s")
}

func TestSwarmTellsWorkingStalledAndNoSignalApart(t *testing.T) {
	jd := jigdtest.Start(t)
	jd.Create("jig", map[string]string{"a.txt": "a\n"})
	// Uno declara en su tarea y en una ruta un carácter que cambia el orden de lectura.
	rows := func() []any {
		out := filasPresencia()
		row := out[3].(map[string]any)
		row["task"], row["paths"] = "tarea \u202eactivo", []string{"nota\u202e.txt"}
		return out
	}
	socket := dobleRespuestas(t, jd.Socket, map[string]func() any{
		"folders": func() any {
			return map[string]any{"project": "jig", "tip": 1, "folders": rows(), "trunk": map[string]any{"tip": 1, "green": 1}}
		},
		"board": func() any {
			return map[string]any{"project": "jig", "now_ms": time.Now().UnixMilli(), "folders": rows(), "approvals": map[string]any{"pending": 0}}
		},
	})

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

	b := body(e.get(t, "/equipo/jig/enjambre"))
	// El que no da señal no cuenta como agente trabajando, pero sigue en la lista.
	mustContain(t, "enjambre", b, "trabajando", "parado", "sin señal", "Comando en marcha desde", "Última actividad", "Último latido", "tarea de lejano", "archivos en el borrador: 3")
	mustNotContain(t, "enjambre", b, "<dt>Carpeta</dt>", "Última foto", "Carpetas libres", "\u202e")
	mustContain(t, "enjambre", b, "tarea ⟨U+202E⟩activo", "nota⟨U+202E⟩.txt")
	f, err := jigd.New(socket).Folders(ctx, "jig")
	if err != nil || f.Busy() != 3 {
		t.Fatalf("ocupados: %d %v", f.Busy(), err)
	}
}
