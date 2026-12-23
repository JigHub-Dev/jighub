package live

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Lo que jig dice en `land_entered` queda guardado por @N, desde que se empezó a leer el diario.
func TestElMotivoDeEntrarSinComprobarQuedaGuardado(t *testing.T) {
	land := func(tx int, why string) map[string]any {
		ev := map[string]any{"seq": tx, "type": "land_entered", "tx": tx, "time_unix_ms": 1000 * tx, "checked": why == ""}
		if why != "" {
			ev["check_skipped"] = why
		}
		return ev
	}
	var mu sync.Mutex
	diary := []any{land(1, "host_only")}
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadBytes('\n')
				var req struct {
					ID   string
					Args struct{ After int }
				}
				_ = json.Unmarshal(line, &req)
				mu.Lock()
				res := map[string]any{"events": diary[min(req.Args.After, len(diary)):], "cursor": len(diary)}
				mu.Unlock()
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": res})
				c.Write(append(b, '\n'))
			}()
		}
	}()

	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	w := &Watcher{Q: q, JD: jigd.New(sock)}
	st := &projState{}
	if err := w.uncheckedEvents(ctx, p, st); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	diary = append(diary, land(2, "server_exec_off"), land(3, ""))
	mu.Unlock()
	if err := w.uncheckedEvents(ctx, p, st); err != nil {
		t.Fatal(err)
	}
	get := func(tx int64) (string, error) {
		return q.GetCheckSkip(ctx, store.GetCheckSkipParams{ProjectID: p.ID, Tx: tx, DesdeMs: 0, HastaMs: 10_000})
	}
	if why, err := get(2); err != nil || why != "server_exec_off" {
		t.Errorf("@2: %q %v", why, err)
	}
	for _, tx := range []int64{1, 3} { // anterior al arranque y comprobado
		if why, err := get(tx); !errors.Is(err, pgx.ErrNoRows) {
			t.Errorf("@%d: %q %v", tx, why, err)
		}
	}

	// Un choque se guarda, y tras un arranque se sigue desde el último guardado: lo que pasó con jighub parado no se pierde.
	ahora := time.Now().UnixMilli() // los de hace más de clashKeep se borran al apuntar el siguiente
	clash := func(seq int) map[string]any {
		return map[string]any{"seq": seq, "type": "conflict", "agent": "ana", "time_unix_ms": ahora + int64(seq), "paths": []string{"a/b.txt"}}
	}
	mu.Lock()
	diary = append(diary, clash(4))
	mu.Unlock()
	if err := w.uncheckedEvents(ctx, p, st); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	diary = append(diary, clash(5))
	mu.Unlock()
	if err := w.uncheckedEvents(ctx, p, &projState{}); err != nil {
		t.Fatal(err)
	}
	rows, err := q.StatsChoques(ctx, store.StatsChoquesParams{ProjectID: p.ID, Tope: 10})
	if err != nil || len(rows) != 2 || rows[0].Agent != "ana" || len(rows[0].Paths) != 1 {
		t.Errorf("choques: %+v %v", rows, err)
	}

	// Tras otro arranque se sigue desde el cursor guardado, haya habido choques o no: el motivo de lo que entró con jighub
	// parado también queda.
	mu.Lock()
	diary = append(diary, land(6, "no_check_declared"))
	mu.Unlock()
	if err := w.uncheckedEvents(ctx, p, &projState{}); err != nil {
		t.Fatal(err)
	}
	if why, err := get(6); err != nil || why != "no_check_declared" {
		t.Errorf("@6: %q %v", why, err)
	}
}
