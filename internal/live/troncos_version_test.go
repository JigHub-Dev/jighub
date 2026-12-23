package live

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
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
						map[string]any{"name": "v1", "state": "abierto", "tip": 3, "origin": origin, "pending_graft": map[string]any{"to": "principal", "count": 0}},
						map[string]any{"name": "propuesta/7", "state": "abierto", "tip": 3, "origin": origin, "pending_graft": map[string]any{"to": "principal", "count": 0}},
					}}
				case "log":
					res = map[string]any{"project": "jig", "tip": 3, "records": []any{record(3), record(2), record(1)}}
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
		if err := w.otherTrunkLands(ctx, p, st); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(seen, []string{"v1@2", "v1@3"}) {
		t.Fatalf("avisados: %v", seen)
	}
}
