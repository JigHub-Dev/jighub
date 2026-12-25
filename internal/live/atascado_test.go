package live_test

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

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// cola es la cola de land de un jigd de juguete.
type cola struct {
	mu      sync.Mutex
	running map[string]any
	waiting []any
	absent  bool // el jigd no conoce `queue`
	gen     int  // sube con cada cambio: `folders` lo devuelve para que el Watcher relea el tablero y la cola
}

func (c *cola) set(running map[string]any, waiting ...any) {
	c.mu.Lock()
	c.running, c.waiting = running, waiting
	c.gen++
	c.mu.Unlock()
}

func lote(id int64, elapsed time.Duration, agents ...string) map[string]any {
	var members []any
	for _, a := range agents {
		members = append(members, map[string]any{"agent": a, "folder": a + "-01", "task": "tarea de " + a})
	}
	return map[string]any{"batch_id": id, "started_ms": 1, "elapsed_ms": elapsed.Milliseconds(), "phase": "check", "members": members}
}

func espera(agent, folder string, waited time.Duration) map[string]any {
	return map[string]any{"agent": agent, "folder": folder, "task": "tarea de " + agent, "since_ms": waited.Milliseconds(), "files": 2, "zones": []string{}}
}

func serveQueue(t *testing.T, c *cola) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	handler := func(op string) (any, bool) {
		c.mu.Lock()
		defer c.mu.Unlock()
		switch op {
		case "folders":
			return map[string]any{"project": "jig", "tip": 3, "folders": []any{}, "trunk": map[string]any{"tip": 3, "green": 1, "unverified": c.gen}}, true
		case "verify_status":
			return map[string]any{"enabled": true, "tip": 3, "incident": nil, "reverts": []any{}}, true
		case "board":
			return map[string]any{"now_ms": time.Now().UnixMilli(), "approvals": map[string]any{"pending": 0}, "concerns": []any{}, "folders": []any{}}, true
		case "log":
			return map[string]any{"project": "jig", "tip": 3, "records": []any{}}, true
		case "queue":
			if c.absent {
				return nil, false
			}
			return map[string]any{"project": "jig", "tip": 3, "waiting": c.waiting, "running": c.running, "recent": []any{}}, true
		}
		return map[string]any{}, true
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
				res, ok := handler(req.Op)
				resp := map[string]any{"id": req.ID, "ok": ok, "result": res}
				if !ok {
					resp = map[string]any{"id": req.ID, "ok": false, "error": map[string]any{"code": "InvalidArgument", "message": "operación desconocida: queue"}}
				}
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(filepath.Join(dir, "s"))
}

type colaEnv struct {
	ctx   context.Context
	q     store.Querier
	p     store.Project
	admin store.User
	resp  store.User // responde por el agente «robot»
	c     *cola
	hub   *notify.Hub
	jd    *jigd.Client
}

func newColaEnv(t *testing.T) *colaEnv {
	t.Helper()
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "internal"})
	admin, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	resp, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "robot", DisplayName: "Robot"})
	if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{"robot"}, UserID: resp.ID, CreatedBy: resp.ID}); err != nil { // responde por «robot» quien lo vinculó
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: admin.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: resp.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	c := &cola{}
	return &colaEnv{ctx: ctx, q: q, p: p, admin: admin, resp: resp, c: c, hub: notify.New(q, nil, nil), jd: serveQueue(t, c)}
}

func (e *colaEnv) watcher() *live.Watcher {
	return &live.Watcher{Q: e.q, JD: e.jd, Hub: e.hub, OrgSlug: "equipo"}
}

func (e *colaEnv) open(t *testing.T, u store.User) []store.ListInboxRow {
	t.Helper()
	rows, err := e.q.ListInbox(e.ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	var out []store.ListInboxRow
	for _, r := range rows {
		if r.Kind == "atascado" {
			out = append(out, r)
		}
	}
	return out
}

func (e *colaEnv) step(t *testing.T, w *live.Watcher) {
	t.Helper()
	if err := w.Step(e.ctx, e.p); err != nil {
		t.Fatal(err)
	}
}

// Un lote que pasa de 10 minutos avisa una sola vez, a quien administra y a quien responde por sus agentes, y el aviso se cierra al
// terminar el lote. Un reinicio de jighub no lo repite.
func TestStuckBatchNotifiesOnceAndClosesWhenItEnds(t *testing.T) {
	e := newColaEnv(t)
	w := e.watcher()
	e.c.set(lote(1797882501946, notify.StuckAfter-time.Minute, "robot"))
	e.step(t, w)
	if rows := e.open(t, e.admin); len(rows) != 0 {
		t.Fatalf("9 minutos todavía no es un atasco: %+v", rows)
	}
	e.c.set(lote(1797882501946, notify.StuckAfter+time.Minute, "robot"), espera("bea", "jig-03", 2*time.Minute))
	e.step(t, w)
	e.step(t, w) // repetir no duplica
	rows := e.open(t, e.admin)
	if len(rows) != 1 || rows[0].Subject != "lote 1797882501946" || rows[0].Href != "/equipo/jig/cola#lote-1797882501946" {
		t.Fatalf("un lote atascado avisa una sola vez y enlaza con la cola: %+v", rows)
	}
	if rows := e.open(t, e.resp); len(rows) != 1 {
		t.Fatalf("quien responde por un agente del lote recibe el aviso: %+v", rows)
	}
	// Un reinicio (estado nuevo en memoria) no repite ni cierra el aviso del mismo lote.
	e.step(t, e.watcher())
	if rows := e.open(t, e.admin); len(rows) != 1 {
		t.Fatalf("tras un reinicio sigue el mismo aviso: %+v", rows)
	}
	// El lote termina: el aviso se cierra.
	e.c.set(nil)
	e.step(t, w)
	if rows := e.open(t, e.admin); len(rows) != 0 {
		t.Fatalf("al terminar el lote el aviso se cierra: %+v", rows)
	}
	// Otro lote atascado vuelve a avisar.
	e.c.set(lote(1797882999999, notify.StuckAfter+time.Second, "robot"))
	e.step(t, w)
	if rows := e.open(t, e.admin); len(rows) != 1 || rows[0].Subject != "lote 1797882999999" {
		t.Fatalf("un lote nuevo avisa de nuevo: %+v", rows)
	}
	// Lo que terminó mientras jighub estaba apagado se cierra en la primera lectura tras arrancar.
	e.c.set(nil)
	e.step(t, e.watcher())
	if rows := e.open(t, e.admin); len(rows) != 0 {
		t.Fatalf("lo que terminó durante el reinicio se cierra al arrancar: %+v", rows)
	}
}

// Un land que lleva más de 10 minutos esperando avisa a quien responde por su agente y a quien administra; si el lote en curso ya está
// atascado, su aviso cubre a quienes esperan y no se publica uno por cada uno.
func TestStuckWaiterNotifiesOnceAndBatchCoversTheQueue(t *testing.T) {
	e := newColaEnv(t)
	w := e.watcher()
	e.c.set(lote(7, time.Minute, "ana"), espera("robot", "jig-02", notify.StuckAfter+2*time.Minute))
	e.step(t, w)
	e.step(t, w)
	rows := e.open(t, e.resp)
	if len(rows) != 1 || rows[0].Subject != "espera jig-02" || rows[0].Href != "/equipo/jig/cola" {
		t.Fatalf("una espera de más de 10 min avisa una sola vez: %+v", rows)
	}
	if rows := e.open(t, e.admin); len(rows) != 1 {
		t.Fatalf("quien administra también recibe la espera atascada: %+v", rows)
	}
	// Menos de 10 minutos no avisa.
	e2 := newColaEnv(t)
	e2.c.set(nil, espera("robot", "jig-02", notify.StuckAfter-time.Minute))
	e2.step(t, e2.watcher())
	if n, _ := e2.q.CountOpenNotifications(e2.ctx, e2.admin.ID); n != 0 {
		t.Fatalf("9 minutos de espera no avisan: %d", n)
	}
	// Ahora el lote en curso también se atasca: avisa él (nombrando a quien espera) y la espera se mantiene abierta sin duplicarse.
	e.c.set(lote(7, notify.StuckAfter+time.Minute, "ana"), espera("robot", "jig-02", notify.StuckAfter+3*time.Minute), espera("bea", "jig-04", notify.StuckAfter+time.Minute))
	e.step(t, w)
	admin := e.open(t, e.admin)
	if len(admin) != 2 { // la espera de robot que ya estaba y el lote; no hay aviso aparte para la espera de bea
		t.Fatalf("con el lote atascado hay un aviso del lote y no uno por cada espera: %+v", admin)
	}
	// La espera termina: se cierra su aviso y queda el del lote.
	e.c.set(lote(7, notify.StuckAfter+2*time.Minute, "ana"))
	e.step(t, w)
	if admin := e.open(t, e.admin); len(admin) != 1 || admin[0].Subject != "lote 7" {
		t.Fatalf("al salir de la espera se cierra su aviso y queda el del lote: %+v", admin)
	}
}

// Si `queue` falla, el paso del Watcher no se rompe ni avisa de nada.
func TestWatcherWithoutQueueOpIsQuiet(t *testing.T) {
	e := newColaEnv(t)
	e.c.absent = true
	e.step(t, e.watcher())
	if n, _ := e.q.CountOpenNotifications(e.ctx, e.admin.ID); n != 0 {
		t.Fatalf("sin cola no hay aviso: %d", n)
	}
}

// La espera que cubría el aviso del lote avisa por su cuenta si el lote termina y sigue esperando.
func TestStuckWaiterStillWaitingAfterBatchIsNotified(t *testing.T) {
	e := newColaEnv(t)
	w := e.watcher()
	e.c.set(lote(7, notify.StuckAfter+time.Minute, "ana"), espera("robot", "jig-02", notify.StuckAfter+time.Minute))
	e.step(t, w)
	e.c.set(nil, espera("robot", "jig-02", notify.StuckAfter+2*time.Minute))
	e.step(t, w)
	if rows := e.open(t, e.admin); len(rows) != 1 || rows[0].Subject != "espera jig-02" {
		t.Fatalf("sigue esperando y nadie lo sabe: %+v", rows)
	}
}

// sinEvento no puede guardar un evento las primeras `fallos` veces; con `tipo`, solo cuenta los de ese tipo.
type sinEvento struct {
	store.Querier
	tipo   string
	fallos int
}

func (s *sinEvento) InsertHubEvent(ctx context.Context, p store.InsertHubEventParams) (store.Event, error) {
	if s.fallos > 0 && (s.tipo == "" || p.Kind == s.tipo) {
		s.fallos--
		return store.Event{}, errors.New("base caída")
	}
	return s.Querier.InsertHubEvent(ctx, p)
}

// Un aviso de atasco que no se pudo guardar se vuelve a intentar en la lectura siguiente.
func TestStuckNoticeIsRetriedAfterAFailure(t *testing.T) {
	e := newColaEnv(t)
	e.hub = notify.New(&sinEvento{Querier: e.q, fallos: 1}, nil, nil)
	w := e.watcher()
	e.c.set(lote(7, notify.StuckAfter+time.Minute, "ana"))
	if err := w.Step(e.ctx, e.p); err == nil {
		t.Fatal("la lectura no dijo que el aviso no se guardó: no se repetiría")
	}
	e.c.set(lote(7, notify.StuckAfter+2*time.Minute, "ana"))
	e.step(t, w)
	if rows := e.open(t, e.admin); len(rows) != 1 {
		t.Fatalf("el aviso no se reintentó: %+v", rows)
	}
}
