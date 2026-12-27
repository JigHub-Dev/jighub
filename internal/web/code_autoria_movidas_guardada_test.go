package web_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"jighub/internal/auth"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/web"
)

// espiaPeticiones pone delante del jigd de verdad un socket que apunta de qué @N se le pide cada petición op.
func espiaPeticiones(t *testing.T, real, op string) (string, func() []uint64) {
	t.Helper()
	dir, err := os.MkdirTemp("", "je")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	var mu sync.Mutex
	var asked []uint64
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				in := bufio.NewReader(conn)
				line, err := in.ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					Op   string
					Args struct{ Tx any }
				}
				_ = json.Unmarshal(line, &req)
				if req.Op == op {
					tx, _ := req.Args.Tx.(float64)
					mu.Lock()
					asked = append(asked, uint64(tx))
					mu.Unlock()
				}
				up, err := net.Dial("unix", real)
				if err != nil {
					return
				}
				defer up.Close()
				if _, err := up.Write(line); err != nil {
					return
				}
				go func() {
					_, _ = io.Copy(up, in)
					up.Close() // quien preguntaba cerró
				}()
				_, _ = io.Copy(conn, up)
			}()
		}
	}()
	return sock, func() []uint64 {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(asked)
	}
}

// Seguir el código movido pide a jig cada diff una vez: tras reiniciar ninguno, con una versión nueva del archivo solo los del
// cambio nuevo, y lo guardado se va con el proyecto.
func TestLosDiffsDeLasMovidasSeGuardan(t *testing.T) {
	jd := jigdtest.Start(t)
	const suma = "func sumaDeLosImportes(lista []int) (total int) {\n\tfor _, importe := range lista { total += importe }\n\treturn total\n}\n"
	const queda = "package demo\n\nconst queda = 1\n"
	jd.Create("demo", map[string]string{"README.md": "# demo\n"})
	alta := jd.Land("demo", "", "escribe la suma", map[string]string{"a.go": queda + "\n" + suma, "b.go": "package demo\n"})
	jd.Land("demo", "", "muda la suma", map[string]string{"a.go": queda, "b.go": "package demo\n\n" + suma})
	sock, asked := espiaPeticiones(t, jd.Socket, "diff")

	pool := dbtest.Pool(t)
	ctx := context.Background()
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	arrancar := func() *web.Server {
		t.Helper()
		srv, err := web.New(ctx, cfg, pool, jigd.New(sock))
		if err != nil {
			t.Fatal(err)
		}
		srv.Bootstrap(ctx)
		return srv
	}
	srv := arrancar()
	q := store.New(pool)
	svc, _ := auth.New(pool, q, cfg.BaseURL, false)
	e := &env{srv: srv, h: srv.Handler(), service: svc, q: q, pl: pool}
	e.login(t)

	movida := `class="bl-n" href="/equipo/demo/cambio/` + strconv.FormatUint(alta, 10) + `"`
	ver := func(what string) {
		t.Helper()
		mustContain(t, what, body(e.get(t, "/equipo/demo/archivo/b.go")), movida, `class="bl-salto"`)
	}
	ver("la primera vez")
	first := len(asked())
	if first == 0 {
		t.Fatal("la primera vez no se pidió ningún diff: la prueba no sigue ninguna línea movida")
	}

	e.h = arrancar().Handler()
	ver("tras reiniciar")
	if got := asked()[first:]; len(got) != 0 {
		t.Errorf("tras reiniciar se volvieron a pedir diffs: de @%v", got)
	}

	before := len(asked())
	nueva := jd.Land("demo", "", "explica el paquete", map[string]string{"b.go": "package demo // las sumas de los importes de cada pedido del mes\n\n" + suma})
	e.h = arrancar().Handler()
	ver("con la versión nueva")
	got := asked()[before:]
	if len(got) == 0 || slices.ContainsFunc(got, func(tx uint64) bool { return tx != nueva }) {
		t.Errorf("con la versión nueva solo se piden los diffs de @%d: %v", nueva, got)
	}

	rows := func() int { return e.cuenta(t, `SELECT count(*) FROM move_diff_cache`) }
	if rows() == 0 {
		t.Fatal("no se guardó ningún diff")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM projects WHERE slug = 'demo'`); err != nil {
		t.Fatal(err)
	}
	if n := rows(); n != 0 {
		t.Errorf("al borrar el proyecto quedan %d diffs guardados", n)
	}
}
