package live

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// jigdContado es un jigd de juguete que anota lo que se le pregunta y falla en lo que se le diga.
type jigdContado struct {
	mu       sync.Mutex
	asked    []string
	broken   map[string]bool
	incident any
	tip      int
	folder   map[string]any // la única carpeta; nil: ninguna
	marks    map[string]any // las marcas del diario de «jig»; nil: jigd no las da
	fijo     map[string]any // por operación, una respuesta que sustituye a la de la escena
	veces    map[string]int // cuántas veces se pidió cada operación de fijo
}

func (j *jigdContado) with(fn func()) {
	j.mu.Lock()
	defer j.mu.Unlock()
	fn()
}

// preguntado devuelve lo preguntado desde la última vez, sin repetir y en orden alfabético.
func (j *jigdContado) preguntado() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := slices.Compact(slices.Sorted(slices.Values(j.asked)))
	j.asked = nil
	return out
}

func (j *jigdContado) answer(op, trunk string) any {
	if res, ok := j.fijo[op]; ok {
		if j.veces == nil {
			j.veces = map[string]int{}
		}
		if j.veces[op]++; j.veces[op] <= 20 { // después vuelve lo de siempre, para que un bucle sin salida acabe
			return res
		}
	}
	origin := map[string]any{"trunk": "principal", "tx": 1}
	switch op {
	case "folders":
		folders := []any{}
		if j.folder != nil {
			folders = append(folders, j.folder)
		}
		return map[string]any{"project": "jig", "tip": j.tip, "folders": folders, "trunk": map[string]any{"tip": j.tip, "incident": j.incident}}
	case "verify_status":
		return map[string]any{"enabled": true, "tip": j.tip, "incident": j.incident}
	case "trunks":
		return map[string]any{"project": "jig", "trunks": []any{map[string]any{"name": "principal", "state": "abierto", "tip": j.tip},
			map[string]any{"name": "v1", "state": "abierto", "tip": 2, "keep": true, "origin": origin, "pending_graft": map[string]any{"to": "principal", "count": 0}}}}
	case "log":
		if trunk != "v1" {
			return map[string]any{"project": "jig", "tip": j.tip, "records": []any{}}
		}
		return map[string]any{"project": "jig", "tip": 2, "records": []any{map[string]any{"tx": 2, "agent": "ana", "motive": "arreglo",
			"time_unix_ms": time.Now().Add(time.Hour).UnixMilli(), "kind": map[string]any{"type": "land"}}}}
	case "projects":
		res := map[string]any{"projects": []string{"jig"}}
		if j.marks != nil {
			res["diaries"] = map[string]any{"jig": j.marks}
		}
		return res
	case "events":
		return map[string]any{"events": []any{}, "cursor": 10}
	case "approvals":
		return map[string]any{"approvals": []any{}}
	}
	return map[string]any{}
}

func (j *jigdContado) serve(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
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
					ID, Op string
					Args   struct {
						Trunk  string
						WaitMs int `json:"wait_ms"`
					}
				}
				_ = json.Unmarshal(line, &req)
				if req.Args.WaitMs > 0 { // el long-poll de `events`: nunca pasa nada
					time.Sleep(100 * time.Millisecond)
				}
				j.mu.Lock()
				j.asked = append(j.asked, req.Op)
				res := map[string]any{"id": req.ID, "ok": true, "result": j.answer(req.Op, req.Args.Trunk)}
				if j.broken[req.Op] {
					res = map[string]any{"id": req.ID, "ok": false, "error": map[string]any{"code": "Internal", "message": "roto"}}
				}
				j.mu.Unlock()
				b, _ := json.Marshal(res)
				c.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(filepath.Join(dir, "s"))
}

type escena struct {
	w   *Watcher
	q   *store.Queries
	p   store.Project
	jig *jigdContado
	b   bucle
}

// nuevaEscena es un proyecto ya leído una vez, con su bucle apuntado y nada pendiente.
func nuevaEscena(t *testing.T) *escena {
	t.Helper()
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	e := &escena{q: q, p: p, jig: &jigdContado{tip: 3}}
	e.w = &Watcher{Q: q, JD: e.jig.serve(t), Hub: notify.New(q, nil, nil), OrgSlug: "equipo", Fast: time.Millisecond}
	e.b = bucle{p.ID, make(chan struct{}, 1)}
	e.w.listen(p, e.b.kick)
	if err := e.w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	e.jig.preguntado()
	return e
}

// aviso entrega eventos y da el paso que provocan.
func (e *escena) aviso(evs ...jigd.Event) error {
	for _, ev := range evs {
		ev.Project = "jig"
		_ = e.w.deliver(ev)
	}
	return e.w.step(context.Background(), e.p, e.w.take(e.p.ID, false))
}

// Cada aviso lee lo que cambió y nada más: es lo que hace que el servidor descanse.
func TestCadaAvisoLeeSoloLoSuyo(t *testing.T) {
	e := nuevaEscena(t)
	for _, c := range []struct {
		ev     jigd.Event
		sinLos []string
	}{
		{jigd.Event{Type: "note_added"}, []string{"verify_status", "trunks", "approvals", "queue", "events"}},
		{jigd.Event{Type: "folder_started"}, []string{"verify_status", "trunks", "approvals", "queue", "events", "board"}},
		{jigd.Event{Type: "land_queued"}, []string{"verify_status", "trunks", "approvals", "events", "board"}},
		{jigd.Event{Type: "verify_finished"}, []string{"trunks", "approvals", "queue", "events", "board"}},
		{jigd.Event{Type: "land_entered", Trunk: "v1"}, []string{"approvals", "queue", "events", "board"}},
	} {
		if err := e.aviso(c.ev); err != nil {
			t.Fatal(err)
		}
		asked := e.jig.preguntado()
		if !slices.Contains(asked, "folders") {
			t.Errorf("%s: no leyó nada: %v", c.ev.Type, asked)
		}
		for _, op := range c.sinLos {
			if slices.Contains(asked, op) {
				t.Errorf("%s no tiene por qué leer %s: %v", c.ev.Type, op, asked)
			}
		}
	}
	// Una foto con alguien mirando: solo las carpetas.
	e.w.Touch("jig")
	if err := e.aviso(jigd.Event{Type: "folder_photo"}); err != nil {
		t.Fatal(err)
	}
	if asked := e.jig.preguntado(); !slices.Equal(asked, []string{"folders"}) {
		t.Errorf("una foto lee %v", asked)
	}
}

// Si la lectura que pedía un aviso falla, se sigue debiendo: el paso siguiente la repite aunque no llegue otro aviso.
func TestUnaLecturaFallidaSeRepite(t *testing.T) {
	e := nuevaEscena(t)
	verified := 0
	e.w.OnVerify = func(_ context.Context, _ store.Project, v jigd.VerifyFull) error {
		if v.Incident != nil {
			verified++
		}
		return nil
	}
	e.jig.with(func() {
		e.jig.broken, e.jig.incident = map[string]bool{"verify_status": true}, map[string]any{"id": 7, "summary": "rojo"}
	})
	if err := e.aviso(jigd.Event{Type: "incident_opened"}); err == nil {
		t.Fatal("una lectura fallida debe salir como error del paso")
	}
	if err := e.aviso(); err == nil || verified != 0 {
		t.Fatalf("sigue rota: %v %d", err, verified)
	}
	e.jig.with(func() { e.jig.broken = nil })
	e.jig.preguntado()
	if err := e.aviso(); err != nil || verified != 1 {
		t.Fatalf("al arreglarse se lee sin otro aviso: %v %d", err, verified)
	}
	if asked := e.jig.preguntado(); slices.Contains(asked, "board") || slices.Contains(asked, "trunks") {
		t.Errorf("solo se repite lo que faltaba: %v", asked)
	}
	if err := e.aviso(); err != nil || len(e.jig.preguntado()) != 0 {
		t.Errorf("sin nada pendiente no se pregunta nada: %v", err)
	}
}

// Lo que falla al publicarse también se debe, aunque jig haya contestado.
func TestLoQueNoSePudoTratarSeRepite(t *testing.T) {
	e := nuevaEscena(t)
	tries := 0
	e.w.OnState = func(context.Context, store.Project, bool) error {
		if tries++; tries == 1 {
			return context.DeadlineExceeded
		}
		return nil
	}
	if err := e.aviso(jigd.Event{Type: "trunk_created"}); err == nil {
		t.Fatal("lo que no se trató debe salir como error del paso")
	}
	for range 2 {
		if err := e.aviso(); err != nil {
			t.Fatal(err)
		}
	}
	if tries != 2 {
		t.Fatalf("se repite hasta conseguirlo, y una vez: %d", tries)
	}
}

// Lo que entra en un tronco de versión sale con su propio aviso, sin esperar al repaso.
func TestElLandDeOtroTroncoSaleConSuAviso(t *testing.T) {
	e := nuevaEscena(t)
	var seen []string
	e.w.OnVersionLand = func(_ context.Context, _ store.Project, trunk string, r jigd.Record) {
		seen = append(seen, jigd.Ref(trunk, r.Tx))
	}
	if err := e.aviso(jigd.Event{Type: "land_entered", Trunk: "v1", Tx: 2}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(seen, []string{"v1@2"}) {
		t.Fatalf("avisados: %v", seen)
	}
}

// Lo que trae el flujo se apunta sin volver a leer el diario; con un hueco en medio, se lee.
func TestElDiarioSoloSeLeeSiFaltaAlgo(t *testing.T) {
	e := nuevaEscena(t) // el diario quedó leído hasta el 10
	skipped := func(seq int64, tx uint64) jigd.Event {
		return jigd.Event{Type: "land_entered", Seq: seq, Tx: tx, CheckSkipped: "host_only", TimeUnixMs: 1000}
	}
	why := func(tx int64) string {
		got, _ := e.q.GetCheckSkip(context.Background(), store.GetCheckSkipParams{ProjectID: e.p.ID, Tx: tx, DesdeMs: 0, HastaMs: 10_000})
		return got
	}
	if err := e.aviso(jigd.Event{Type: "folder_photo", Seq: 11}, skipped(12, 4)); err != nil {
		t.Fatal(err)
	}
	if asked := e.jig.preguntado(); slices.Contains(asked, "events") || why(4) != "host_only" {
		t.Errorf("el motivo venía en el aviso: %q, preguntado %v", why(4), asked)
	}
	if cur, err := e.q.DiaryCursor(context.Background(), e.p.ID); err != nil || cur != 12 {
		t.Errorf("tras un arranque se sigue desde el 12: %d %v", cur, err)
	}
	if err := e.aviso(jigd.Event{Type: "reset"}, skipped(20, 5)); err != nil {
		t.Fatal(err)
	}
	if asked := e.jig.preguntado(); !slices.Contains(asked, "events") {
		t.Errorf("con un hueco hay que leer el diario: %v", asked)
	}
}

// Las paradas y los atascos no llegan por ningún aviso: el paso deja puesta la hora de volver a mirar.
func TestLoQueDependeDelRelojTieneSuHora(t *testing.T) {
	e := nuevaEscena(t)
	st := e.w.state[e.p.ID]
	if !st.boardAt.IsZero() || !st.queueAt.IsZero() {
		t.Fatal("sin nadie trabajando no hay nada que vigilar")
	}
	e.jig.with(func() { e.jig.folder = map[string]any{"folder": "jig-01", "state": "busy", "agent": "robot"} })
	if err := e.aviso(jigd.Event{Type: "folder_started"}); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(st.boardAt); left <= notify.StalledAfter-time.Minute || left > notify.StalledAfter {
		t.Errorf("una carpeta recién empezada se mira a las 2 h: %v", left)
	}
	st.boardAt = time.Now()
	e.jig.preguntado()
	if err := e.aviso(); err != nil || !slices.Contains(e.jig.preguntado(), "board") {
		t.Errorf("al llegar la hora se mira el tablero: %v", err)
	}
	now := time.Now()
	q := jigd.Queue{Waiting: []jigd.QueueWaiting{{SinceMs: 60_000}, {SinceMs: 9 * 60_000}, {SinceMs: 60 * 60_000}}}
	if got := stuckAt(q, now).Sub(now); got < time.Minute || got > time.Minute+2*time.Second {
		t.Errorf("la que antes se atasca, a los 10 minutos de esperar: %v", got)
	}
}

// Lo que se relee por si acaso espera su turno; un aviso o alguien mirando pasan delante.
func TestSoloEsperaTurnoLoQueNadieEspera(t *testing.T) {
	w := &Watcher{Fast: time.Millisecond, turns: make(chan struct{})}
	a := apunta(w, "a")
	p := store.Project{ID: a.id, JigdProject: "a"}
	on := &atomic.Bool{}
	on.Store(true)
	l := &loop{kick: a.kick, following: on, every: time.Hour, review: time.Now().Add(time.Hour), last: time.Now()}
	try := func(d time.Duration) (turn, ok bool) {
		ctx, cancel := context.WithTimeout(context.Background(), d)
		defer cancel()
		return w.await(ctx, p, l)
	}
	w.checkAll()
	if _, ok := try(2 * batchWait); ok {
		t.Fatal("sin turno no se lee")
	}
	_ = w.deliver(jigd.Event{Project: "a", Type: "note_added"})
	if turn, ok := try(20 * time.Second); !ok || turn {
		t.Fatalf("un aviso no espera turno: %v %v", turn, ok)
	}
	if got := w.take(a.id, false).reads; got != readBoard {
		t.Fatalf("el aviso se lleva lo suyo y lo demás sigue en la cola: %b", got)
	}
	go func() { w.turns <- struct{}{} }()
	if turn, ok := try(20 * time.Second); !ok || !turn {
		t.Fatalf("con turno se lee: %v %v", turn, ok)
	}
	if got := w.take(a.id, true).reads; got != readAll {
		t.Fatalf("y se lee todo: %b", got)
	}
	w.checkAll()
	w.Touch("a")
	if turn, ok := try(20 * time.Second); !ok || !turn {
		t.Fatalf("si alguien mira no espera turno: %v %v", turn, ok)
	}
}

// Un jig que repite la misma página, en el diario o en la historia de un tronco, se corta y no se da por leído.
func TestVivoSinAvance(t *testing.T) {
	e := nuevaEscena(t) // el diario quedó leído hasta el 10
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	e.jig.with(func() {
		e.jig.fijo = map[string]any{
			"events": map[string]any{"events": []any{}, "cursor": 10, "more": true},
			"log":    map[string]any{"records": []any{}, "more": true, "next_before": 50},
		}
	})
	veces := func(op string) (n int) {
		e.jig.with(func() { n = e.jig.veces[op] })
		return
	}
	err := e.w.uncheckedEvents(ctx, e.p, e.w.state[e.p.ID])
	if err == nil || !strings.Contains(err.Error(), "no avanza") || veces("events") > 2 {
		t.Errorf("diario: %d llamadas, %v", veces("events"), err)
	}
	lands, err := e.w.landsAfter(ctx, "jig", "0", 1)
	if err == nil || !strings.Contains(err.Error(), "no avanza") || len(lands) != 0 || veces("log") > 2 {
		t.Errorf("tronco: %d llamadas, %d lands, %v", veces("log"), len(lands), err)
	}

	// El seguidor del diario espera en vez de repetir la petición sin pausa.
	e.jig.with(func() { e.jig.veces = nil })
	e.w.StreamBackoff = time.Hour
	short, stop := context.WithTimeout(context.Background(), time.Second)
	defer stop()
	var following atomic.Bool
	e.w.follow(short, e.p, &following)
	if veces("events") > 2 || following.Load() {
		t.Errorf("seguidor: %d llamadas, siguiendo %v", veces("events"), following.Load())
	}
}
