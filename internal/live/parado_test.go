package live_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// carpeta es el estado de la carpeta de un jigd de juguete para probar el aviso de agente parado.
type carpeta struct {
	mu        sync.Mutex
	state     string
	idleS     int64
	lastPhoto int64
	photos    int
}

func (c *carpeta) set(state string, idleS, lastPhoto int64, photos int) {
	c.mu.Lock()
	c.state, c.idleS, c.lastPhoto, c.photos = state, idleS, lastPhoto, photos
	c.mu.Unlock()
}

func serveFolder(t *testing.T, c *carpeta) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	handler := func(op string) any {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch op {
		case "folders":
			return map[string]any{"project": "jig", "tip": 3, "folders": []any{map[string]any{"folder": "jig-01", "state": c.state, "agent": "robot", "task": "migrar", "base_tx": 2, "busy_since_ms": c.lastPhoto - 1000,
				"last_photo_ms": c.lastPhoto, "photos": c.photos, "paths": []string{}}}, "trunk": map[string]any{"tip": 3, "green": 1, "unverified": 0}}
		case "verify_status":
			return map[string]any{"enabled": true, "tip": 3, "incident": nil, "reverts": []any{}}
		case "board":
			if c.state != "busy" {
				return map[string]any{"approvals": map[string]any{"pending": 0}, "concerns": []any{}, "folders": []any{}}
			}
			return map[string]any{"now_ms": time.Now().UnixMilli(), "approvals": map[string]any{"pending": 0}, "concerns": []any{},
				"folders": []any{map[string]any{"folder": "jig-01", "agent": "robot", "task": "migrar", "idle_s": c.idleS, "files": 1}}}
		case "log":
			return map[string]any{"project": "jig", "tip": 3, "records": []any{}}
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
				var req struct{ ID, Op string }
				_ = json.Unmarshal(line, &req)
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": handler(req.Op)})
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(filepath.Join(dir, "s"))
}

func TestStalledAgentNotifiesOnceAndClosesWhenActivityReturns(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	c := &carpeta{}
	stalled := int64(notify.StalledAfter/time.Second) + 600
	photo := time.Now().Add(-time.Duration(stalled) * time.Second).UnixMilli()
	c.set("busy", stalled, photo, 4)
	hub := notify.New(q, nil, nil)
	jd := serveFolder(t, c)
	w := &live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"}
	open := func() []store.ListInboxRow {
		rows, err := q.ListInbox(ctx, store.ListInboxParams{UserID: owner.ID, MaxFilas: 50})
		if err != nil {
			t.Fatal(err)
		}
		var out []store.ListInboxRow
		for _, r := range rows {
			if r.Kind == "parado" {
				out = append(out, r)
			}
		}
		return out
	}
	step := func(w *live.Watcher) {
		t.Helper()
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	step(w)
	step(w)
	rows := open()
	if len(rows) != 1 || rows[0].Subject != "parado:jig-01" || rows[0].Href != "/equipo/jig/enjambre" {
		t.Fatalf("una carpeta parada avisa una sola vez: %+v", rows)
	}
	if want := "robot lleva más de 2 h sin actividad en jig-01"; rows[0].Title != want {
		t.Errorf("título: %q", rows[0].Title)
	}
	// Un reinicio (estado nuevo en memoria) no repite el aviso de la misma parada ni lo cierra.
	w2 := &live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"}
	step(w2)
	if rows := open(); len(rows) != 1 {
		t.Fatalf("tras un reinicio sigue el mismo aviso: %+v", rows)
	}
	// Vuelve la actividad (una foto nueva): el aviso se cierra.
	c.set("busy", 20, time.Now().UnixMilli(), 5)
	step(w)
	if rows := open(); len(rows) != 0 {
		t.Fatalf("al volver la actividad el aviso se cierra: %+v", rows)
	}
	// Otra parada, con otra última foto, avisa de nuevo; liberar la carpeta la cierra.
	c.set("busy", stalled, photo+60000, 6)
	step(w)
	if rows := open(); len(rows) != 1 {
		t.Fatalf("una parada nueva avisa de nuevo: %+v", rows)
	}
	c.set("free", 0, photo+60000, 7)
	step(w)
	if rows := open(); len(rows) != 0 {
		t.Fatalf("liberar la carpeta cierra el aviso: %+v", rows)
	}
	// Si la parada terminó mientras jighub estaba apagado, el primer paso tras arrancar cierra lo que quedó abierto.
	c.set("busy", stalled, photo+120000, 8)
	step(w)
	if len(open()) != 1 {
		t.Fatal("tercera parada")
	}
	c.set("busy", 5, time.Now().UnixMilli(), 9)
	step(&live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"})
	if rows := open(); len(rows) != 0 {
		t.Fatalf("lo que terminó durante el reinicio se cierra al arrancar: %+v", rows)
	}
}

func TestBoardBelowTheThresholdDoesNotNotify(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	_ = q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"})
	c := &carpeta{}
	c.set("busy", int64(notify.StalledAfter/time.Second)-60, time.Now().UnixMilli(), 1)
	w := &live.Watcher{Q: q, JD: serveFolder(t, c), Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	if n, _ := q.CountOpenNotifications(ctx, owner.ID); n != 0 {
		t.Fatalf("menos de 2 h sin foto no avisa: %d", n)
	}
}
