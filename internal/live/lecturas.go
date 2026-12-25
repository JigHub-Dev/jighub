package live

// Qué se vuelve a leer de jig y cuándo. Un aviso del diario no dice cómo quedó el proyecto, solo qué parte cambió: cada tipo pide
// lo suyo (readsOf), y nada más. Lo pedido se debe hasta que se leyó y se publicó: si algo falla se repite (projState.owe).
//
// Lo que no llega por el diario porque depende del reloj (un agente parado, una cola atascada) tiene su hora en projState, y cada
// reviewEvery se repasa todo por si acaso. En lo que toca a todos los proyectos a la vez (un arranque, un hueco en el flujo, el
// repaso) solo se leen aquellos cuyo diario se movió (marcas.go), por turnos (turns), y lo que alguien mira o tuvo un aviso pasa
// delante.

import (
	"context"
	"maps"
	"math/rand/v2"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/backoff"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// reads son partes de un proyecto que hay que volver a leer.
type reads uint16

const (
	readFolders   reads = 1 << iota // `folders`; va en todos los pasos, y con él se ve si la punta avanzó
	readNotices                     // avisos de reparación
	readTrunks                      // los troncos que no son el principal
	readVerify                      // `verify_status` del principal
	readDiary                       // choques y motivos sin comprobar (sincheck.go)
	readBoard                       // reparos y agentes parados
	readApprovals                   // aprobaciones de todos los troncos
	readQueue                       // la cola de land
	readState                       // lo que cuelga de OnState: propuestas
	readAll       = 1<<iota - 1
)

const readVerifier = readFolders | readVerify | readNotices // un aviso de reparación sustituye al de la reversión: se miran juntos

// readsOf es lo que pide cada evento del tronco principal. Un tipo que no está aquí lo pide todo; con 0 no hay nada que leer.
var readsOf = map[string]reads{
	"folder_started": readFolders, "folder_released": readFolders, "child_started": readFolders, "child_finished": readFolders,
	"land_queued": readFolders | readQueue, "land_batch_started": readFolders | readQueue, "land_rejected": readFolders | readQueue,
	"land_entered": readFolders | readQueue | readVerify | readState, // el verificador, porque al entrar se cierran los `fixes`
	"conflict":     readDiary,

	"verify_queued": readFolders, "verify_claimed": readFolders, "verify_started": readFolders, "server_exec_changed": readVerifier,
	"verify_finished": readVerifier, "incident_opened": readVerifier, "incident_closed": readVerifier, "tx_reverted": readVerifier,
	"revert_held": readVerifier, "hold_closed": readVerifier,

	"approval_pending": readFolders | readBoard | readApprovals | readState, "approval_decided": readFolders | readBoard | readApprovals | readState,
	"notice_created": readNotices, "notice_claimed": readNotices, "notice_escalated": readNotices, "notice_closed": readNotices,
	"note_added": readBoard, "concern_resolved": readBoard,
	"trunk_created": readTrunks | readState, "trunk_closed": readTrunks | readState,

	"folder_photo":       0, // solo si alguien mira (hear)
	"access":             0, // jigd anota cada acceso por red: sus propias lecturas harían girar al Watcher
	"trunk_idle_warning": 0, "marker_created": 0, "marker_moved": 0, "marker_deleted": 0, "push_unlinked": 0, "derivative_created": 0,
	"access_changed": 0, "group_changed": 0, "export_scan_skipped": 0,
	"upload_started": 0, "upload_ended": 0, // lo que entra de una subida llega con su `land_entered`
}

// readsFor es lo que pide un evento. Lo que pasa en otro tronco no está en las lecturas del principal: se miran los troncos, y las
// propuestas, que viven en uno.
func readsFor(ev jigd.Event) reads {
	r, known := readsOf[ev.Type]
	if !known {
		return readAll
	}
	if onPrincipal(ev) {
		if ev.Type == "land_entered" && ev.CheckSkipped != "" {
			r |= readDiary
		}
		return r
	}
	if r&readVerify != 0 {
		r = r&^readVerify | readTrunks | readState
	}
	return r &^ (readQueue | readDiary)
}

func onPrincipal(ev jigd.Event) bool { return ev.Trunk == "" || ev.Trunk == jigd.Principal }

const (
	// reviewEvery es cada cuánto se repasa entero un proyecto sigan o no llegando avisos; por el socket, donde solo se sigue el
	// diario del principal, reviewSocket.
	reviewEvery  = 30 * time.Minute
	reviewSocket = 30 * time.Second
	// turnEvery separa las lecturas enteras de proyectos por los que nadie espera.
	turnEvery = 200 * time.Millisecond
	// lookEvery es lo más a menudo que las fotos de las carpetas refrescan las pantallas, y watchedEvery cada cuánto se miran las
	// carpetas de un proyecto abierto en una pantalla: la señal de un agente se pierde sin que jig avise.
	lookEvery    = 3 * time.Second
	watchedEvery = 30 * time.Second
	// fullEvery es cada cuánto se lee entero un proyecto que alguien mira con el flujo cortado.
	fullEvery = 15 * time.Second
	// batchWait junta los avisos que llegan seguidos.
	batchWait = 500 * time.Millisecond
	// alertEvery es cada cuánto se mira si terminó una parada ya avisada: que vuelva la actividad no despierta a nadie.
	alertEvery = 5 * time.Minute
	// pulseEvery es cada cuánto se confirma cómo está un proyecto sin novedades (OnNow): lo que no se confirma caduca
	// (panorama.Fresh).
	pulseEvery = 5 * time.Minute
	// retryBase es la primera espera antes de repetir una lectura que falló.
	retryBase = 2 * time.Second
	// tailMax es cuántos sucesos del diario espera un proyecto sin apuntar; con más, se leen de jig.
	tailMax = 500
)

// wanted es lo que hay que hacer en el próximo paso de una fila.
type wanted struct {
	reads reads
	look  bool // cambió algo que solo ven las pantallas
	tail  diaryTail
	// seen es hasta dónde queda leído el diario si el paso no deja nada pendiente; nil: aún no se sabe, o falta algo en la cola.
	seen jigd.DiaryMarks
}

func (a *wanted) add(b wanted) {
	a.seen = b.seen
	a.reads |= b.reads
	a.look = a.look || b.look
	a.tail.add(b.tail)
}

// diaryTail es lo que el flujo trajo del diario del principal desde la última vez que se apuntó: los sucesos que se guardan y
// hasta dónde llegó. Con gap falta algo en medio y se lee de jig.
type diaryTail struct {
	gap    bool
	events []jigd.Event
	seen   int64
}

func (d *diaryTail) add(x diaryTail) {
	if d.gap || x.gap || len(d.events)+len(x.events) > tailMax {
		*d = diaryTail{gap: true}
		return
	}
	d.events, d.seen = append(d.events, x.events...), max(d.seen, x.seen)
}

// wake es el bucle de una fila a ojos del flujo: la fila que sigue, por dónde despertarlo y lo que se le ha pedido. Dos filas
// pueden seguir el mismo proyecto de jig.
type wake struct {
	p     store.Project
	kick  chan<- struct{}
	now   wanted
	later reads // lo que puede esperar turno

	seen   jigd.DiaryMarks // hasta dónde se conoce el diario de cada tronco (marcas.go); nil: no se sabe
	unsure bool            // falta comparar seen con lo que dice jig
	doing  bool            // lo último pedido se está leyendo, o no se pudo
}

func (l *wake) ring() {
	select {
	case l.kick <- struct{}{}:
	default: // ya hay un paso pendiente
	}
}

// ask pide lecturas; soon es ya, y si no, por turno. Pedirlo todo es que pudo perderse algo del diario.
func (l *wake) ask(r reads, soon bool) {
	if r == readAll {
		l.now.tail = diaryTail{gap: true}
	}
	if soon {
		l.now.reads |= r
	} else {
		l.later |= r
	}
	l.ring()
}

// listen apunta el bucle de una fila para que lo despierten.
func (w *Watcher) listen(p store.Project, kick chan<- struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wakes == nil {
		w.wakes = map[uuid.UUID]*wake{}
	}
	w.wakes[p.ID] = &wake{p: p, kick: kick}
}

// want pide lecturas de una fila.
func (w *Watcher) want(id uuid.UUID, r reads, soon bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.wakes[id]; l != nil {
		l.ask(r, soon)
	}
}

// Reread pide que un proyecto se relea entero ya: cambió en jighub algo que decide qué se hace con lo leído.
func (w *Watcher) Reread(project uuid.UUID) { w.want(project, readAll, true) }

// hear reparte un evento del diario a los bucles que siguen su proyecto. No espera a nadie: un proyecto lento o que falla no frena
// a los demás.
func (w *Watcher) hear(ev jigd.Event) {
	r := readsFor(ev)
	if (ev.Type == "upload_started" || ev.Type == "upload_ended") && w.OnUpload != nil {
		w.OnUpload(ev.Project)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.wakes {
		if l.p.JigdProject != ev.Project {
			continue
		}
		l.heardUpTo(ev)
		if onPrincipal(ev) && ev.Seq > 0 {
			x := diaryTail{seen: ev.Seq}
			if r&readDiary != 0 && r != readAll {
				x.events = []jigd.Event{ev}
			}
			l.now.tail.add(x)
		}
		switch {
		case r != 0:
			l.ask(r, true)
		case ev.Type == "folder_photo" && w.watchedLocked(l.p):
			l.now.look = true
			l.ring()
		}
	}
}

// waiting es lo que tiene pedido una fila, sin llevárselo.
func (w *Watcher) waiting(id uuid.UUID) (now, later reads, look bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.wakes[id]; l != nil {
		return l.now.reads, l.later, l.now.look
	}
	return 0, 0, false
}

// take se lleva lo pedido; con turn, también lo que esperaba turno.
func (w *Watcher) take(id uuid.UUID, turn bool) wanted {
	w.mu.Lock()
	defer w.mu.Unlock()
	l := w.wakes[id]
	if l == nil {
		return wanted{}
	}
	got := l.now
	l.now = wanted{}
	if turn {
		got.reads |= l.later
		l.later = 0
	}
	l.doing = l.doing || got.reads != 0
	if l.later == 0 && !l.unsure {
		got.seen = maps.Clone(l.seen)
	}
	return got
}

// settled anota que un paso terminó sin dejar nada a deber.
func (w *Watcher) settled(id uuid.UUID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.wakes[id]; l != nil {
		l.doing = false
	}
}

// glance refresca un proyecto que alguien acaba de abrir en una pantalla.
func (w *Watcher) glance(match func(store.Project) bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.wakes {
		if match(l.p) {
			l.now.look = true
			l.ring()
		}
	}
}

// look deja anotado que el próximo paso mire las carpetas aunque no haya nada más que leer.
func (w *Watcher) look(id uuid.UUID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if l := w.wakes[id]; l != nil {
		l.now.look = true
	}
}

// giveTurns deja pasar un proyecto cada turnEvery hasta que termine el contexto.
func (w *Watcher) giveTurns(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case w.turns <- struct{}{}: // sin nadie que pida turno, aquí se queda sin despertar
		}
		if !backoff.Sleep(ctx, turnEvery) {
			return
		}
	}
}

// loop es el estado de la espera del bucle de una fila.
type loop struct {
	kick      <-chan struct{}
	following *atomic.Bool
	every     time.Duration // entre repasos
	review    time.Time     // cuándo toca el siguiente
	deep      time.Time     // cuándo leerlo entero aunque su diario no se mueva
	last      time.Time     // último paso
	fails     int           // pasos fallidos seguidos
}

// spread reparte los repasos: sin esto caerían todos a la vez, cada uno a los 30 minutos del arranque.
func spread(d time.Duration) time.Duration { return time.Duration(rand.Int64N(int64(d))) }

// await espera a que toque el próximo paso de la fila. turn: el paso se lleva también lo que esperaba turno. ok falso: hay que
// terminar.
func (w *Watcher) await(ctx context.Context, p store.Project, l *loop) (turn, ok bool) {
	retry := l.last.Add(stepDelay(min(w.Fast, retryBase), l.fails))
	var batch time.Time
	for {
		now := time.Now()
		if !now.Before(l.review) {
			// Con marcas, de lo que cambió se encarga giveRounds.
			if !w.marked.Load() || !now.Before(l.deep) {
				w.want(p.ID, readAll, false)
				l.deep = now.Add(deepEvery)
			}
			l.review = now.Add(l.every)
		}
		soon, later, look := w.waiting(p.ID)
		watched, following := w.watched(p), l.following.Load()
		at := l.review
		by := func(t time.Time) {
			if !t.IsZero() && t.Before(at) {
				at = t
			}
		}
		var turns <-chan struct{}
		if later != 0 && !watched {
			turns = w.turns
			if turns == nil { // sin nadie que reparta turnos (Run), no hay cola
				soon |= later
			}
		} else {
			soon |= later
		}
		if soon != 0 {
			if batch.IsZero() {
				batch = now.Add(batchWait)
			}
			by(batch)
		}
		if look {
			by(l.last.Add(lookEvery))
		}
		if l.fails > 0 {
			by(retry)
		}
		w.mu.Lock()
		st := w.state[p.ID]
		w.mu.Unlock()
		if watched {
			if following && (st == nil || st.lider) {
				by(l.last.Add(watchedEvery))
			} else {
				by(l.last.Add(w.Fast))
			}
		}
		if st != nil && l.fails == 0 {
			by(st.boardAt)
			by(st.queueAt)
			by(st.historyAt)
			if following { // con el flujo cortado no se sabe si lo último leído sigue siendo así
				by(st.pulseAt)
			}
		}
		timer := time.NewTimer(time.Until(at))
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, false
		case <-l.kick:
			timer.Stop()
		case <-turns:
			timer.Stop()
			return true, true
		case <-timer.C:
			if at != l.review {
				if watched {
					w.look(p.ID)
				}
				if watched && !following && (st == nil || time.Since(st.fullAt) > fullEvery) {
					w.want(p.ID, readAll, true)
				}
				return watched || turns == nil, true
			}
		}
	}
}
