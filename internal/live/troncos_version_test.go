package live

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Un tronco de versión numera lo suyo desde su nacimiento: aunque naciera de principal@50, sus @2 y @3 son nuevos. Se avisan
// una vez, sin el nacimiento; el de una propuesta no.
func TestLoQueEntraEnUnTroncoDeVersionSeAvisaUnaVez(t *testing.T) {
	now := time.Now().Add(time.Hour).UnixMilli()
	var tip atomic.Int64
	tip.Store(3)
	record := func(tx int) any {
		return map[string]any{"tx": tx, "agent": "ana", "motive": "arreglo", "time_unix_ms": now, "kind": map[string]any{"type": "land"}}
	}
	origin := map[string]any{"trunk": "principal", "tx": 50}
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
				var req struct{ ID, Op string }
				_ = json.Unmarshal(line, &req)
				res := map[string]any{}
				switch req.Op {
				case "trunks":
					res = map[string]any{"project": "jig", "trunks": []any{
						map[string]any{"name": "principal", "state": "abierto", "tip": 60},
						map[string]any{"name": "v1", "state": "abierto", "tip": tip.Load(), "origin": origin, "pending_graft": map[string]any{"to": "principal", "count": 0}},
						map[string]any{"name": "propuesta/7", "state": "abierto", "tip": 3, "origin": origin, "pending_graft": map[string]any{"to": "principal", "count": 0}},
					}}
				case "log":
					records := []any{record(3), record(2), record(1)}
					if tip.Load() == 4 { // entró con jighub parado
						old := map[string]any{"tx": 4, "agent": "ana", "motive": "arreglo", "kind": map[string]any{"type": "land"},
							"time_unix_ms": time.Now().Add(-time.Hour).UnixMilli()}
						records = append([]any{old}, records...)
					}
					res = map[string]any{"project": "jig", "tip": tip.Load(), "records": records}
				}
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
	var seen []string
	w := &Watcher{Q: q, JD: jigd.New(sock)}
	w.OnVersionLand = func(_ context.Context, _ store.Project, trunk string, r jigd.Record) {
		seen = append(seen, jigd.Ref(trunk, r.Tx))
	}
	st := &projState{}
	for range 2 {
		if err := w.trunkReads(ctx, p, st); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(seen, []string{"v1@2", "v1@3"}) {
		t.Fatalf("avisados: %v", seen)
	}
	// Otro proceso sigue desde lo guardado: solo lo que entró después, aunque sea de antes de arrancar.
	tip.Store(4)
	seen = nil
	if err := w.trunkReads(ctx, p, &projState{}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{"v1@4"}) {
		t.Fatalf("tras reiniciar: %v", seen)
	}
}
