package live_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// jigdCongelado es un jigd de juguete que aplica ventanas y tiene, si se le deja, un incidente `frozen` en el tronco v1.
// Con version no aplica ventanas y v1 es un tronco que se conserva, con un incidente corriente. Con reverted, el verificador ha
// revertido v1@2 con v1@3.
type jigdCongelado struct {
	mu       sync.Mutex
	open     bool
	version  bool
	reverted bool
	change   int // mueve la firma de `folders` para que el mismo Watcher relea
}

func (d *jigdCongelado) set(open bool) {
	d.mu.Lock()
	d.open, d.change = open, d.change+1
	d.mu.Unlock()
}

func (d *jigdCongelado) serve(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	answer := func(op string, args map[string]any) any {
		d.mu.Lock()
		defer d.mu.Unlock()
		switch op {
		case "ping":
			if d.version {
				return map[string]any{"capabilities": []string{}}
			}
			return map[string]any{"capabilities": []string{jigd.CapFreezeWindows}}
		case "folders":
			return map[string]any{"project": "jig", "tip": 1, "folders": []any{}, "trunk": map[string]any{"tip": 1, "green": 1, "unverified": d.change}}
		case "trunks":
			var incident any
			if d.open {
				incident = 5
			}
			return map[string]any{"project": "jig", "trunks": []any{
				map[string]any{"name": "principal", "state": "abierto", "tip": 1},
				map[string]any{"name": "v1", "state": "abierto", "tip": 2, "incident": incident, "keep": d.version,
					"pending_graft": map[string]any{"to": "principal", "count": 1}},
			}}
		case "verify_status":
			var incident any
			if d.open && args["trunk"] == "v1" {
				reason := "frozen"
				if d.version {
					reason = ""
				}
				incident = map[string]any{"id": 5, "reason": reason, "tip": 2, "green": 1, "summary": "pkg::TestCobro", "suspects": []int{2}, "tests": []string{"pkg::TestCobro"}}
			}
			reverts := []any{}
			if d.reverted && args["trunk"] == "v1" {
				reverts = []any{map[string]any{"tx": 2, "revert_tx": 3, "agent": "ana", "motive": "rompe", "summary": "x", "time_ms": time.Now().UnixMilli()}}
			}
			return map[string]any{"enabled": true, "tip": 1, "incident": incident, "reverts": reverts}
		case "show":
			if args["trunk"] == "v1" { // v1@3, con el informe del verificador
				return map[string]any{"tx": 3, "time_unix_ms": 7, "kind": map[string]any{"type": "revert", "of": 2}, "report": map[string]any{"revert": 3, "time_ms": 7}}
			}
		case "board":
			return map[string]any{"approvals": map[string]any{"pending": 0}, "concerns": []any{}, "folders": []any{}}
		case "log":
			return map[string]any{"project": "jig", "tip": 1, "records": []any{}}
		}
		return map[string]any{}
	}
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
					ID, Op string
					Args   map[string]any
				}
				_ = json.Unmarshal(line, &req)
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": answer(req.Op, req.Args)})
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(filepath.Join(dir, "s"))
}

// El incidente `frozen` de un tronco que no es el principal sale en «Para mirar», sobrevive a un reinicio y se cierra solo.
func TestIncidenteFrozenDeOtroTroncoSaleEnParaMirar(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &jigdCongelado{open: true}
	jd, hub := d.serve(t), notify.New(q, nil, nil)
	watcher := func() *live.Watcher { return &live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"} }
	step := func(w *live.Watcher) []store.ListInboxRow {
		t.Helper()
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
		return countKind(t, q, owner, "incidente")
	}
	w := watcher()
	got := step(w)
	if len(got) != 1 || !strings.Contains(got[0].Title, "Una congelación frena la reversión en equipo/jig (tronco v1)") || got[0].Href != "/equipo/jig/troncos?tronco=v1#incidente-5" {
		t.Fatalf("al abrirse: %+v", got)
	}
	if got = step(watcher()); len(got) != 1 {
		t.Fatalf("tras reiniciar sigue abierto: %+v", got)
	}
	w = watcher()
	step(w)
	d.set(false)
	if got = step(w); len(got) != 0 {
		t.Fatalf("cerrado en jig, cerrado aquí: %+v", got)
	}
}

// Un tronco de versión en rojo avisa aunque no haya ventanas de congelación, y el aviso se cierra al arreglarse.
func TestIncidenteDeTroncoDeVersionSaleEnParaMirar(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &jigdCongelado{open: true, version: true}
	jd, hub := d.serve(t), notify.New(q, nil, nil)
	w := &live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"}
	step := func() []store.ListInboxRow {
		t.Helper()
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
		return countKind(t, q, owner, "incidente")
	}
	got := step()
	if len(got) != 1 || !strings.Contains(got[0].Title, "Incidente abierto en equipo/jig (tronco v1)") || got[0].Href != "/equipo/jig/troncos?tronco=v1#incidente-5" {
		t.Fatalf("al abrirse: %+v", got)
	}
	d.set(false)
	w = &live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"} // lo que se arregló con jighub apagado también se cierra
	if got = step(); len(got) != 0 {
		t.Fatalf("arreglado en jig, cerrado aquí: %+v", got)
	}
	// Y su cierre sale también fuera (webhook y actividad).
	if closed, err := q.HubEventExists(ctx, "incidente-cerrado:"+p.ID.String()+":v1:5"); err != nil || !closed {
		t.Fatalf("sin evento de cierre: %v", err)
	}
}

// La reversión en un tronco de versión avisa como las de principal, una sola vez aunque jighub reinicie.
func TestReversionDeTroncoDeVersionSaleEnParaMirarUnaVez(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &jigdCongelado{version: true, reverted: true}
	jd, hub := d.serve(t), notify.New(q, nil, nil)
	for start := range 2 {
		w := &live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"}
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
		got := countKind(t, q, owner, "reversion")
		if len(got) != 1 || !strings.Contains(got[0].Title, "El servidor revirtió v1@2 en equipo/jig") || got[0].Href != "/equipo/jig/comparar/v1@2..3" || got[0].Tx != nil {
			t.Fatalf("arranque %d: %+v", start+1, got)
		}
	}
}
