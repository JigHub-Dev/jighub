package index_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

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
	return fakeLogWith(t, n, cut, nil)
}

// fakeLogWith deja retocar cada registro antes de servirlo.
func fakeLogWith(t *testing.T, n, cut int, edit func(tx int, rec map[string]any)) *jigd.Client {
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
					rec := map[string]any{
						"tx": tx, "parent": tx - 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "files": 1,
						"folder": "f", "motive": "m", "task": "t", "links": 0, "has_notes": false, "time_unix_ms": 1797865682778,
					}
					if edit != nil {
						edit(tx, rec)
					}
					recs = append(recs, rec)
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

// `jig push` a un proyecto recién creado sustituye su @1: lo indexado antes no puede quedarse.
func TestRefreshReplacesFirstAfterPush(t *testing.T) {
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
	// El @1 del proyecto vacío, con otra hora y otro motivo que el que llega después.
	if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: 1, Kind: "land", Motive: "proyecto creado",
		LandedAt: pgtype.Timestamptz{Time: time.UnixMilli(1), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	if err := q.SetIndexState(ctx, store.SetIndexStateParams{ProjectID: p.ID, IndexedTip: 1}); err != nil {
		t.Fatal(err)
	}
	for _, tip := range []int{1, 1} { // la segunda vez ya no hay nada que rehacer
		if _, _, err := index.Refresh(ctx, q, fakeLog(t, tip), p); err != nil {
			t.Fatal(err)
		}
	}
	row, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: 1})
	if err != nil || row.Motive != "m" {
		t.Fatalf("@1 = %q, %v", row.Motive, err)
	}
}

// Un `log` que repite lo más nuevo en vez de seguir hacia atrás se corta y se dice.
func TestRefreshSinAvance(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	q := store.New(pool)
	org, err := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "acme", Name: "Acme"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	jd := fakeLogWith(t, 3, 0, func(_ int, rec map[string]any) { rec["tx"] = 3 })
	if _, _, err := index.Refresh(ctx, q, jd, p); err == nil || !strings.Contains(err.Error(), "no avanza") {
		t.Errorf("%v", err)
	}
}

// Lo subido desde git guarda el autor de la confirmación, que es lo que enseña el historial; en un cambio corriente lo que
// diga de sí no se toma.
func TestElIndiceGuardaElAutorDeGitDeLoImportado(t *testing.T) {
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
	_, _, err = index.Refresh(ctx, q, fakeLogWith(t, 2, 0, func(tx int, rec map[string]any) {
		rec["claimed"] = map[string]any{"author": "Ana Pérez <ana@example.com>"}
		if tx == 1 {
			rec["origin_commit"], rec["task"] = "0123456789012345678901234567890123456789", jigd.UploadTask
		}
	}), p)
	if err != nil {
		t.Fatal(err)
	}
	for tx, want := range map[int64]string{1: "Ana Pérez", 2: ""} {
		row, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: tx})
		if err != nil || row.GitAuthor != want {
			t.Fatalf("@%d: autor de git %q, se esperaba %q (%v)", tx, row.GitAuthor, want, err)
		}
	}
}
