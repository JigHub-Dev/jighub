package index_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"

	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// fakeLog sirve un tronco de n registros: responde `log` con from/to/limit como jigd (del más nuevo al más viejo).
func fakeLog(t *testing.T, n int) *jigd.Client {
	return fakeLogCut(t, n, 0)
}

// fakeLogCut es fakeLog que corta: un rango que empieza después de cut (si cut no es 0) falla.
func fakeLogCut(t *testing.T, n, cut int) *jigd.Client {
	t.Helper()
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
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				var req struct {
					ID   string
					Args map[string]float64
				}
				_ = json.Unmarshal(line, &req)
				from, to, limit := int(req.Args["from"]), int(req.Args["to"]), int(req.Args["limit"])
				if cut > 0 && from > cut && to != n {
					conn.Write([]byte(`{"id":"` + req.ID + `","ok":false,"error":{"code":"Busy","message":"cortado"}}` + "\n"))
					return
				}
				if to == 0 || to > n {
					to = n
				}
				if from == 0 {
					from = 1
				}
				recs := []map[string]any{}
				for tx := to; tx >= from && len(recs) < limit; tx-- {
					recs = append(recs, map[string]any{
						"tx": tx, "parent": tx - 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "files": 1,
						"folder": "f", "motive": "m", "task": "t", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778,
					})
				}
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": map[string]any{"tip": n, "records": recs}})
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

func TestRefreshIndexesTrunkIncrementally(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	added, tip, err := index.Refresh(ctx, q, fakeLog(t, 450), p)
	if err != nil || added != 450 || tip != 450 {
		t.Fatalf("primer refresco: añadidos=%d punta=%d err=%v", added, tip, err)
	}
	n, _ := q.CountTrunk(ctx, p.ID)
	if n != 450 {
		t.Fatalf("el índice tiene %d filas, esperaba 450", n)
	}
	added, _, err = index.Refresh(ctx, q, fakeLog(t, 450), p)
	if err != nil || added != 0 {
		t.Fatalf("segundo refresco sin cambios: añadidos=%d err=%v", added, err)
	}
	added, tip, err = index.Refresh(ctx, q, fakeLog(t, 455), p)
	if err != nil || added != 5 || tip != 455 {
		t.Fatalf("refresco incremental: añadidos=%d punta=%d err=%v", added, tip, err)
	}
}

// Una historia larga que se corta a medias sigue donde quedó, y lo más nuevo se ve desde el primer intento.
func TestRefreshKeepsProgress(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := index.Refresh(ctx, q, fakeLogCut(t, 900, 600), p); err == nil {
		t.Fatal("el corte no se notó")
	}
	state, err := q.GetIndexState(ctx, p.ID)
	if err != nil || state.IndexedTip != 600 {
		t.Fatalf("avance guardado: %+v %v", state, err)
	}
	if n, _ := q.CountTrunk(ctx, p.ID); n != 800 { // @1..@600 y los 200 más nuevos
		t.Fatalf("el índice tiene %d filas, esperaba 800", n)
	}
	added, tip, err := index.Refresh(ctx, q, fakeLog(t, 900), p)
	if err != nil || added != 300 || tip != 900 {
		t.Fatalf("el resto: añadidos=%d punta=%d err=%v", added, tip, err)
	}
}
