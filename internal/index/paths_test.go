package index_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/community"
	"jighub/internal/dbtest"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// bigTx es cuántos archivos añade @1: más de dos lotes de RefreshPaths.
const bigTx = 4500

// fakeTrunk es un jigd de juguete con tres cambios: @1 añade bigTx archivos, @2 modifica uno y borra otro, @3 añade uno.
func fakeTrunk(t *testing.T) *jigd.Client {
	t.Helper()
	changes := map[int][]map[string]any{
		2: {{"op": "modify", "path": "src/f0000.go", "size": 20}, {"op": "delete", "path": "src/f0001.go", "size": 0}},
		3: {{"op": "add", "path": `docs/guía "final".md`, "size": 7}},
	}
	for i := range bigTx {
		changes[1] = append(changes[1], map[string]any{"op": "add", "path": fmt.Sprintf("src/f%04d.go", i), "size": 10})
	}
	rec := func(tx int) map[string]any {
		return map[string]any{"tx": tx, "parent": tx - 1, "agent": "ana", "kind": map[string]any{"type": "land"}, "files": len(changes[tx]),
			"folder": "f", "motive": "m", "task": "t", "has_notes": false, "time_unix_ms": 1797865682778}
	}
	dir, err := os.MkdirTemp("", "jh")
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
					Op   string
					Args map[string]any
				}
				_ = json.Unmarshal(line, &req)
				num := func(k string) int { v, _ := req.Args[k].(float64); return int(v) }
				var result map[string]any
				switch req.Op {
				case "log":
					to := num("to")
					if to == 0 || to > 3 {
						to = 3
					}
					recs := []map[string]any{}
					for tx := to; tx >= max(num("from"), 1) && len(recs) < num("limit"); tx-- {
						r := rec(tx)
						r["links"] = 0
						recs = append(recs, r)
					}
					result = map[string]any{"tip": 3, "records": recs}
				case "show":
					result = rec(num("tx"))
					result["links"] = map[string]any{"in": []any{}, "out": []any{}}
					result["changes"] = changes[num("tx")][:min(len(changes[num("tx")]), 1000)] // jig lista como mucho 1000
				case "diff":
					files := []map[string]any{}
					for _, c := range changes[num("tx")] {
						files = append(files, map[string]any{"path": c["path"], "op": c["op"]})
					}
					result = map[string]any{"files": files, "stat_only": true}
				case "tree":
					entries := []map[string]any{}
					for i := range bigTx {
						entries = append(entries, map[string]any{"name": fmt.Sprintf("f%04d.go", i), "kind": "file", "size": 10})
					}
					result = map[string]any{"entries": entries}
				}
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": result})
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

// appPool es un pool sometido a la RLS sobre el esquema de `admin`. Si el usuario de pruebas es superusuario (se la salta) las
// conexiones toman el rol sin privilegios; si no lo es, ya la obedece (las tablas la tienen forzada también para su dueño).
// Con cloud lleva además el gancho de organización, como el pool del modo nube; sin él es el del modo single.
func appPool(t *testing.T, admin *pgxpool.Pool, cloud bool) *pgxpool.Pool {
	t.Helper()
	ctx := context.Background()
	var exempt bool
	if err := admin.QueryRow(ctx, "SELECT rolsuper OR rolbypassrls FROM pg_roles WHERE rolname = current_user").Scan(&exempt); err != nil {
		t.Fatal(err)
	}
	cfg := admin.Config()
	if exempt {
		role := dbtest.AppRole(t, admin)
		cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
			_, err := c.Exec(ctx, "SET ROLE "+role)
			return err
		}
	}
	if cloud {
		rls.Install(cfg)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// El índice de rutas se llena con un rol sujeto a la RLS, en las tres formas en que corre: modo single, petición web de una
// organización y trabajo de la cola (mantenimiento).
func TestRefreshPathsFillsPathTouchUnderRLS(t *testing.T) {
	admin := dbtest.Pool(t)
	jd := fakeTrunk(t)
	single, cloud := appPool(t, admin, false), appPool(t, admin, true)
	bg := context.Background()

	for _, mode := range []struct {
		name string
		pool *pgxpool.Pool
		ctx  func(org store.Organization) context.Context
	}{
		{"single", single, func(store.Organization) context.Context { return bg }},
		{"nube-web", cloud, func(o store.Organization) context.Context { return rls.WithOrg(bg, o.ID) }},
		{"nube-cola", cloud, func(store.Organization) context.Context { return rls.Maintenance(bg, "prueba: trabajo de la cola") }},
	} {
		t.Run(mode.name, func(t *testing.T) {
			q := store.New(mode.pool)
			org, err := q.UpsertOrg(bg, store.UpsertOrgParams{Slug: "o-" + mode.name, Name: mode.name})
			if err != nil {
				t.Fatal(err)
			}
			ctx := mode.ctx(org)
			p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
			if err != nil {
				t.Fatal(err)
			}

			// Este rol obedece a la RLS: el COPY que usaba el índice sigue siendo imposible.
			_, err = mode.pool.CopyFrom(ctx, pgx.Identifier{"path_touch"}, []string{"project_id", "path", "tx", "op", "size"},
				pgx.CopyFromRows([][]any{{p.ID, "x", int64(1), "add", int64(0)}}))
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != "0A000" {
				t.Fatalf("el COPY debía fallar por la RLS (0A000): %v", err)
			}

			if _, _, err := index.Refresh(ctx, q, jd, p); err != nil {
				t.Fatalf("índice del tronco: %v", err)
			}
			count := func() (rows, wrongOrg int) {
				t.Helper()
				err := admin.QueryRow(bg, "SELECT count(*), count(*) FILTER (WHERE org_id <> $2) FROM path_touch WHERE project_id = $1", p.ID, org.ID).Scan(&rows, &wrongOrg)
				if err != nil {
					t.Fatal(err)
				}
				return rows, wrongOrg
			}
			done, upTo, err := index.RefreshPaths(ctx, q, jd, p, 0)
			if err != nil || done != 3 || upTo != 3 {
				t.Fatalf("índice de rutas: hechos=%d hasta=%d err=%v", done, upTo, err)
			}
			if rows, wrong := count(); rows != bigTx+3 || wrong != 0 {
				t.Fatalf("path_touch tiene %d filas (%d de otra organización), esperaba %d", rows, wrong, bigTx+3)
			}
			paths, err := q.PathsMatching(ctx, store.PathsMatchingParams{ProjectID: p.ID, Tx: 3, Patterns: []string{}, Lim: 2 * bigTx})
			if err != nil || len(paths) != bigTx {
				t.Fatalf("archivos en @3: %d err=%v, esperaba %d", len(paths), err, bigTx)
			}
			// Pasado el tope de `show`, la ruta está y con su tamaño.
			if far, err := q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: "src/f4000.go", Tx: 3}); err != nil || far.Tx != 1 || far.Size != 10 {
				t.Fatalf("archivo más allá de las 1000 rutas de `show`: %+v err=%v", far, err)
			}
			last, err := q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: `docs/guía "final".md`, Tx: 3})
			if err != nil || last.Tx != 3 || last.Op != "add" || last.Size != 7 {
				t.Fatalf("la fila con comillas y acentos: %+v err=%v", last, err)
			}

			// Rehacer los mismos @N no duplica ni falla.
			if err := q.SetTouchTip(ctx, store.SetTouchTipParams{ProjectID: p.ID, TouchTip: 0}); err != nil {
				t.Fatal(err)
			}
			if done, _, err := index.RefreshPaths(ctx, q, jd, p, 0); err != nil || done != 3 {
				t.Fatalf("segunda pasada: hechos=%d err=%v", done, err)
			}
			if rows, _ := count(); rows != bigTx+3 {
				t.Fatalf("tras repetir hay %d filas, esperaba %d", rows, bigTx+3)
			}

			// Lo que una versión anterior dejó cortado en 1000 rutas se completa, una vez.
			if _, err := admin.Exec(bg, "DELETE FROM path_touch WHERE project_id = $1 AND tx = 1 AND path >= 'src/f1000.go'", p.ID); err != nil {
				t.Fatal(err)
			}
			for _, want := range []int{1, 0} {
				if fixed, err := index.RepairPaths(ctx, q, jd, p); err != nil || fixed != want {
					t.Fatalf("completar lo cortado: %d err=%v, esperaba %d", fixed, err, want)
				}
			}
			if rows, _ := count(); rows != bigTx+3 {
				t.Fatalf("tras completar hay %d filas, esperaba %d", rows, bigTx+3)
			}

			// El resto de lo que Código lee y escribe sobre ese índice, con el mismo contexto: nada falla ni sale vacío.
			if h, err := q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: "src/f0000.go", Tx: 3, Limit: 10}); err != nil || len(h) != 2 {
				t.Fatalf("historia del archivo: %d err=%v", len(h), err)
			}
			if h, err := q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: "src/", Tx: 3, Limit: 10}); err != nil || len(h) != 2 {
				t.Fatalf("historia de la carpeta: %d err=%v", len(h), err)
			}
			if h, err := q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: "", Tx: 3, Limit: 2}); err != nil || len(h) != 2 || h[0].Tx != 3 || h[1].Tx != 2 {
				t.Fatalf("historia de la raíz, la página más nueva: %+v err=%v", h, err)
			}
			if e, err := q.LastTouchByEntry(ctx, store.LastTouchByEntryParams{ProjectID: p.ID, Tx: 3}); err != nil || len(e) != 2 {
				t.Fatalf("último cambio por entrada: %d err=%v", len(e), err)
			}
			if err := q.PutBlame(ctx, store.PutBlameParams{ProjectID: p.ID, Path: "src/f0000.go", Tx: 2, NLines: 1, Runs: []byte(`[{"s":1,"n":1,"tx":2}]`), RenamedFrom: []string{}}); err != nil {
				t.Fatalf("guardar autoría: %v", err)
			}
			if _, err := q.GetBlame(ctx, store.GetBlameParams{ProjectID: p.ID, Path: "src/f0000.go", Tx: 2}); err != nil {
				t.Fatalf("leer autoría: %v", err)
			}
			if ok, err := index.RefreshFacets(ctx, q, jd, p); err != nil || !ok {
				t.Fatalf("facetas: calculó=%v err=%v", ok, err)
			}
			if f, err := q.GetProjectFacets(ctx, p.ID); err != nil || len(f.Languages) != 1 || f.Languages[0] != "Go" {
				t.Fatalf("facetas guardadas: %+v err=%v", f, err)
			}
			if root, err := community.New(mode.pool, q).RootFiles(ctx, p.ID); err != nil || len(root) != 1 {
				t.Fatalf("raíz y docs/ para comunidad: %v err=%v", root, err)
			}
			if c, err := q.SymbolCoverage(ctx, store.SymbolCoverageParams{ProjectID: p.ID, Tx: 3, Exts: []string{".go"}, MaxFiles: 1 << 40, MaxBytes: 1 << 60}); err != nil || c.Missing != bigTx-1 {
				t.Fatalf("símbolos por indexar: %d err=%v", c.Missing, err)
			}

			if mode.pool == cloud { // otra organización no ve el índice ni puede escribirlo
				other := rls.WithOrg(bg, p.ID) // un id que no es ninguna organización
				if paths, err := q.PathsMatching(other, store.PathsMatchingParams{ProjectID: p.ID, Tx: 3, Patterns: []string{}, Lim: 10}); err != nil || len(paths) != 0 {
					t.Fatalf("otra organización ve %d rutas (err=%v)", len(paths), err)
				}
				if err := q.InsertPathTouches(other, store.InsertPathTouchesParams{ProjectID: p.ID, Tx: 4, Touches: []byte(`[{"path":"a","op":"add","size":1}]`)}); err == nil {
					t.Fatal("otra organización pudo escribir en el índice")
				}
			}
		})
	}
}
