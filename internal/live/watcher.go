package live

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"io"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/backoff"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/notify"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Watcher sondea jigd y publica los hechos nuevos. Sondea cada Fast mientras alguien mira el proyecto (hubo una petición de
// su franja hace poco, o hay un suscriptor del Bus) y cada Slow si nadie mira, para no cargar a jigd sin motivo.
type Watcher struct {
	Q       store.Querier
	JD      *jigd.Client
	Hub     *notify.Hub
	Bus     *Bus
	OrgSlug string // respaldo si no se puede leer la organización de un proyecto
	// OnLand se llama con el proyecto y el agente de cada cambio nuevo del tronco (topes por agente).
	OnLand func(ctx context.Context, p store.Project, agent string)
	// OnTrunkLand se llama con cada cambio nuevo del tronco principal y la hora a la que entró (lo que se salta una congelación).
	OnTrunkLand func(ctx context.Context, p store.Project, tx uint64, agent string, at time.Time)
	// OtherTrunksFrozen dice si algún tronco que no es principal está congelado y desde cuándo, y OnOtherTrunkLand se llama con
	// cada cambio que entra en ellos entretanto (congelado_troncos.go). Sin las dos, esos troncos no se leen.
	OtherTrunksFrozen func(ctx context.Context, projectID uuid.UUID) (time.Time, bool, error)
	OnOtherTrunkLand  func(ctx context.Context, p store.Project, trunk string, tx uint64, agent string, at time.Time)
	// OnVersionLand se llama con cada cambio nuevo de un tronco de versión abierto, y OnVersionRun con cada corrida nueva del
	// verificador en uno que se conserva (webhooks `trunk.land`, `trunk.green` y `trunk.red`). trunk nunca es el principal ni
	// el de una propuesta.
	OnVersionLand func(ctx context.Context, p store.Project, trunk string, r jigd.Record)
	OnVersionRun  func(ctx context.Context, p store.Project, trunk string, ok bool, scope string, tip uint64, durationMs int64)
	// OnVerify se llama con cada lectura de verify_status que salió bien (issues cierra los `fixes` y reabre al revertir).
	OnVerify func(ctx context.Context, p store.Project, v jigd.VerifyFull)
	// OnTrunkVerify, lo mismo de cada tronco de versión que se conserva (issues cierra los de sus incidentes).
	OnTrunkVerify func(ctx context.Context, p store.Project, trunk string, v jigd.VerifyFull)
	// OnTrunkClosed se llama con cada tronco de versión ya cerrado, una vez desde que se arranca (issues cierra los de sus
	// incidentes: ya no van a volver a verde). Si falla, se repite en la próxima lectura.
	OnTrunkClosed func(ctx context.Context, p store.Project, trunk string) error
	// OnState se llama cuando algo del proyecto cambió (o cada 15 s) con tipMoved = el tronco avanzó desde la última vez (o es la
	// primera pasada). Propuestas lo usa para resolver las aprobaciones de zona pendientes y recalcular sus comprobaciones.
	OnState func(ctx context.Context, p store.Project, tipMoved bool)
	// OnRun se llama con cada corrida nueva del verificador (verde o rojo) vista por primera vez y reciente.
	OnRun func(ctx context.Context, p store.Project, ok bool, scope string, tip uint64, durationMs int64)
	// OnNow, si no es nil, recibe en cada paso del líder cómo está el proyecto ahora (internal/panorama): `folders`, el
	// incidente abierto, las aprobaciones pendientes en principal y los cambios en rojo sin revertir.
	OnNow func(ctx context.Context, p store.Project, f jigd.Folders, in *jigd.Incident, approvals, held int)
	Fast  time.Duration
	Slow  time.Duration
	// HistoryQuiet es cuánto se espera a que una subida de historia deje de crecer antes de anunciarla; 0: historyQuiet.
	HistoryQuiet time.Duration
	// StreamBackoff es la primera espera antes de volver a pedir el diario tras un fallo (luego se dobla); 0: un segundo.
	StreamBackoff time.Duration
	// Lider dice si este proceso publica. Con dos procesos sobre la misma base (una actualización) solo uno escribe avisos, índice
	// y webhooks; el otro solo mantiene vivas sus propias pantallas. nil: este proceso es el único.
	Lider func() bool

	slugs sync.Map // org_id -> slug

	mu      sync.Mutex
	seen    map[string]time.Time // proyecto -> última vez que alguien lo miró
	state   map[uuid.UUID]*projState
	running map[uuid.UUID]bool // filas con su bucle
	forced  map[uuid.UUID]bool // filas cuyo próximo paso debe releer verify_status, board y aprobaciones ya
	wakes   map[uuid.UUID]wake // solo con jig por red: a quién despierta el flujo de todos los proyectos

	streaming atomic.Bool // el flujo de todos los proyectos está abierto
}

// wake es el bucle de una fila a ojos del flujo: el proyecto de jig que sigue y por dónde despertarlo. Dos filas pueden seguir el
// mismo.
type wake struct {
	jigd string
	kick chan<- struct{}
}

// fullEvents son los eventos de jig tras los cuales conviene releer el estado completo sin esperar los 15 s: una aprobación decidida o
// pendiente, un land que entró y una reversión. (Las fotos de las carpetas son frecuentes y no lo piden.)
var fullEvents = map[string]bool{"approval_pending": true, "approval_decided": true, "land_entered": true, "tx_reverted": true}

// force anota que el próximo paso de la fila debe releer todo.
func (w *Watcher) force(id uuid.UUID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.forceLocked(id)
}

func (w *Watcher) forceLocked(id uuid.UUID) {
	if w.forced == nil {
		w.forced = map[uuid.UUID]bool{}
	}
	w.forced[id] = true
}

func (w *Watcher) takeForced(id uuid.UUID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	f := w.forced[id]
	delete(w.forced, id)
	return f
}

type projState struct {
	// Lo último leído del verificador y del tablero, para OnNow.
	nowIncident           *jigd.Incident
	nowApprovals, nowHeld int

	started    bool
	lastTip    uint64
	sig        string
	indexed    bool // el índice del tronco se puso al día al armar este estado
	pushed     bool // ya se vio enlazado por `jig push` con la punta en @1
	incidentID int64
	pending    map[string]bool // aprobaciones pendientes vistas
	approvSet  bool            // ya se cerraron los avisos de aprobaciones que se decidieron antes de este arranque
	concerns   map[string]bool
	// Avisos de reparación abiertos, las reversiones que cubren y hasta cuándo no preguntar a un jigd que no los tiene.
	repairs        map[string]bool
	covered        map[trunkTx]bool
	byVerifier     map[trunkTx]bool // reversión -> la hizo el verificador (jigd.Show.ByVerifier); se pregunta una vez
	removed        map[trunkTx]int  // reversión -> cuántos archivos quitó; se pregunta una vez
	noRepairsUntil time.Time
	stalled        map[string]bool // carpetas con aviso de agente parado abierto
	stalledSet     bool            // ya se cerraron los avisos de paradas que terminaron antes de este arranque
	stuck          stuckState      // avisos de cola atascada abiertos (atascado.go)
	lastRunMs      int64
	nextFull       time.Time
	lider          bool    // con qué papel se armó este estado: al cambiar se empieza de cero
	lastEvent      int64   // suplente: último evento durable repetido al Bus
	link           string  // el nombre de jig con el que se armó
	incSet         bool    // ya se cerraron los avisos de incidentes que terminaron antes de este arranque
	held           *string // reversiones retenidas ya avisadas (retenida.go); nil: todavía sin mirar
	// Incidentes de los demás troncos (congelado.go): el avisado de cada uno y si ya se leyeron.
	trunkIncident map[string]int64
	trunksRead    bool
	trunkClosed   map[string]bool // troncos cerrados de los que ya se avisó a OnTrunkClosed
	// trunkRuns es la última corrida vista de cada tronco de versión y runsSince desde cuándo se cuentan: lo anterior a este
	// proceso no se repite.
	trunkRuns map[string]int64
	runsSince int64
	// Lo congelado fuera de principal (congelado_troncos.go): desde cuándo mira este proceso y el último @N visto de cada tronco.
	otherBorn   time.Time
	otherSeen   map[string]uint64
	diary       *int64 // cursor propio del diario de jig (sincheck.go); nil: todavía sin leer
	diarySeeded bool   // ya se miró desde dónde seguir según lo guardado
	diarySaved  int64  // el cursor que ya está guardado
	brought     uint64 // último @N de historia subida sin anunciar (historia.go)
	broughtSeen time.Time
}

// Touch anota que alguien mira el proyecto: el sondeo pasa a ser rápido unos segundos.
func (w *Watcher) Touch(jigdProject string) {
	w.mu.Lock()
	if w.seen == nil {
		w.seen = map[string]time.Time{}
	}
	w.seen[jigdProject] = time.Now()
	w.mu.Unlock()
}

func (w *Watcher) watched(p store.Project) bool {
	if w.Bus != nil && w.Bus.Watching(p.ID) {
		return true
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return time.Since(w.seen[p.JigdProject]) < 30*time.Second
}

// Run corre hasta que el contexto termine. Cada proyecto tiene su propio bucle (cada uno dueño de su estado).
//
// Con jig P4.1 el bucle no sondea: espera a que el diario de eventos traiga algo y vuelve a leer el estado, con un margen de
// seguridad de 30 s. Por red hay un solo flujo SSE para todos los proyectos (followAll); por el socket, cada bucle sigue el suyo con
// long-poll (`events` con cursor y `wait_ms`). Mientras el diario no responde, sondea a Fast/Slow.
func (w *Watcher) Run(ctx context.Context) {
	if w.Fast == 0 {
		w.Fast = 3 * time.Second
	}
	if w.Slow == 0 {
		w.Slow = 20 * time.Second
	}
	var wg sync.WaitGroup
	defer wg.Wait() // quien apaga espera a que termine lo que se estaba repartiendo
	if w.JD.CanStream() {
		wg.Add(1)
		go func() { defer wg.Done(); w.followAll(ctx) }()
	}
	listFails := 0
	for {
		projects, err := w.Q.ListAllProjects(ctx)
		if err != nil {
			listFails++
			obs.BackgroundErrors.Inc("vivo")
			if logStreak(listFails) {
				slog.Warn("vivo: no se pudieron listar los proyectos; se reintenta", "error", err, "fallos_seguidos", listFails)
			}
		} else if listFails > 0 {
			slog.Info("vivo: la lista de proyectos volvió", "fallos_seguidos", listFails)
			listFails = 0
		}
		for _, p := range projects {
			// Ni en duda ni desligada (su nombre ya no es de jig).
			if p.JigdDoubtMs == nil && p.JigdUnlinkedName == nil && w.start(p.ID) {
				wg.Add(1)
				go func() { defer wg.Done(); w.runProject(ctx, p) }()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(listDelay(listFails)):
		}
	}
}

// errChanged es que la fila desapareció, quedó en duda o apunta a otro proyecto de jig: su bucle termina.
var errChanged = errors.New("el proyecto de jig de la fila ya no es el que se vigilaba")

// start reserva el bucle de una fila; false si ya lo tiene.
func (w *Watcher) start(id uuid.UUID) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.running == nil {
		w.running = map[uuid.UUID]bool{}
	}
	if w.running[id] {
		return false
	}
	w.running[id] = true
	return true
}

// stop olvida el bucle y el estado de una fila; el siguiente listado lo arranca de nuevo si sigue en pie.
func (w *Watcher) stop(id uuid.UUID) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.running, id)
	delete(w.state, id)
	delete(w.wakes, id)
	delete(w.forced, id)
}

// reread es la fila como está ahora; errChanged si desapareció, quedó en duda o apunta a otro proyecto de jig.
func (w *Watcher) reread(ctx context.Context, p store.Project) (store.Project, error) {
	cur, err := w.Q.GetProjectByID(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errChanged
	}
	if err != nil {
		return p, err
	}
	if cur.JigdDoubtMs != nil || cur.JigdProject != p.JigdProject ||
		p.JigdCreatedMs != nil && (cur.JigdCreatedMs == nil || *cur.JigdCreatedMs != *p.JigdCreatedMs) {
		return p, errChanged
	}
	return cur, nil
}

// still se llama entre leer de jig y publicar: la comparación pudo dejar la fila en duda mientras tanto.
func (w *Watcher) still(ctx context.Context, p store.Project) error {
	_, err := w.reread(ctx, p)
	return err
}

// maxStepBackoff es lo más que espera un proyecto entre pasos tras fallar varias veces seguidas.
const maxStepBackoff = time.Minute

// listDelay es la espera entre listados de proyectos: 30 s, y con la base caída 30 s a 2 min con retroceso.
func listDelay(fails int) time.Duration {
	if fails == 0 {
		return 30 * time.Second
	}
	return backoff.Delay(fails-1, 5*time.Second, 2*time.Minute)
}

// stepDelay es la espera hasta el próximo paso de un proyecto: la normal (every) o, tras `fails` pasos fallidos seguidos, un
// retroceso exponencial con tope en maxStepBackoff (nunca menor que every).
func stepDelay(every time.Duration, fails int) time.Duration {
	if fails == 0 {
		return every
	}
	return max(every, backoff.Delay(fails, every, max(every, maxStepBackoff)))
}

// logStreak dice si el fallo número n (1, 2, 3…) de una racha merece línea de registro: el primero y los de potencias de dos
// (2, 4, 8…), para que una caída larga no llene el registro.
func logStreak(n int) bool { return n > 0 && n&(n-1) == 0 }

// safeStep corre Step y convierte un pánico en error: un bug en el procesado de un proyecto no tumba el proceso.
func (w *Watcher) safeStep(ctx context.Context, p store.Project) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pánico en el paso: %v", r)
		}
	}()
	return w.Step(ctx, p)
}

func (w *Watcher) runProject(ctx context.Context, p store.Project) {
	defer w.stop(p.ID)
	ctx, cancel := context.WithCancel(ctx) // al terminar también deja de seguir el diario
	defer cancel()
	kick := make(chan struct{}, 1)
	following := &w.streaming // por red hay un solo flujo para todos (followAll)
	if w.JD.CanStream() {
		w.listen(p, kick) // antes del primer paso: lo que llegue mientras lee lo vuelve a despertar
	} else {
		following = new(atomic.Bool)
		go w.follow(ctx, p, kick, following) // con su copia: solo usa la fila y el nombre
	}
	fails := 0
	// step corre un paso y lleva la cuenta de fallos seguidos: el registro cuenta el primero, las potencias de dos y la recuperación.
	// step relee la fila antes de cada paso; false: el bucle termina.
	step := func() bool {
		cur, err := w.reread(ctx, p)
		if err == nil {
			p.OrgID, p.Slug, p.Name, p.Visibility, p.JigdCreatedMs = cur.OrgID, cur.Slug, cur.Name, cur.Visibility, cur.JigdCreatedMs
			err = w.safeStep(ctx, cur)
		}
		switch {
		case errors.Is(err, errChanged):
			return false
		case err == nil:
			if fails > 0 {
				slog.Info("vivo: el proyecto volvió a responder", "proyecto", p.Slug, "fallos_seguidos", fails)
			}
			fails = 0
		case ctx.Err() == nil:
			fails++
			obs.BackgroundErrors.Inc("vivo")
			if logStreak(fails) {
				slog.Warn("vivo: paso fallido; se reintenta con retroceso", "proyecto", p.Slug, "error", err, "fallos_seguidos", fails)
			}
		}
		return true
	}
	if !step() {
		return
	}
	for {
		every := w.Slow
		switch {
		case following.Load():
			every = 30 * time.Second // red de seguridad: lo normal es que llegue un evento antes
		case w.watched(p):
			every = w.Fast
		}
		select {
		case <-ctx.Done():
			return
		case <-kick:
			// Junta los eventos que lleguen en medio segundo (las fotos de las carpetas son frecuentes).
			select {
			case <-time.After(500 * time.Millisecond):
			case <-ctx.Done():
				return
			}
			select {
			case <-kick:
			default:
			}
		case <-time.After(stepDelay(every, fails)):
		}
		if !step() {
			return
		}
	}
}

// streamWait es la espera creciente antes de volver a pedir el diario a un jig que no contesta o lo rechaza; si jig pide más, se le
// hace caso.
func (w *Watcher) streamWait(fails *int, err error) time.Duration {
	after, _ := jigd.Limited(err)
	d := backoff.Delay(*fails, w.StreamBackoff, 2*time.Minute)
	*fails++
	return max(d, jigd.Jitter(after))
}

// listen apunta el bucle de una fila al flujo de todos los proyectos.
func (w *Watcher) listen(p store.Project, kick chan<- struct{}) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.wakes == nil {
		w.wakes = map[uuid.UUID]wake{}
	}
	w.wakes[p.ID] = wake{p.JigdProject, kick}
}

// nudge despierta a los bucles que siguen ese proyecto de jig (vacío: a todos); con full, su próximo paso relee todo. No espera a
// nadie: un proyecto lento o que falla no frena a los demás.
func (w *Watcher) nudge(jigdProject string, full bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, l := range w.wakes {
		if jigdProject != "" && l.jigd != jigdProject {
			continue
		}
		if full {
			w.forceLocked(id)
		}
		select {
		case l.kick <- struct{}{}:
		default: // ya hay un paso pendiente
		}
	}
}

// deliver reparte un evento del flujo. El diario es solo el aviso: lo que se publica lo lee después cada bucle.
func (w *Watcher) deliver(ev jigd.Event) error {
	switch {
	case ev.Type == "access": // jigd anota cada acceso por red; si despertara al Watcher, sus propias lecturas lo harían girar
	case ev.Type == "reset" && ev.Project == "": // un hueco que puede ser de cualquiera
		w.nudge("", true)
	case ev.Project != "" && ev.Trunk != "" && ev.Trunk != "principal" && (ev.Type == "approval_pending" || ev.Type == "approval_decided"):
		w.nudge(ev.Project, true) // lo retenido en otro tronco también se avisa
	case ev.Project == "" || ev.Trunk != "" && ev.Trunk != "principal": // las pantallas en vivo y los avisos son del tronco principal
	default: // con `reset` se perdieron eventos de ese proyecto: se relee todo
		w.nudge(ev.Project, fullEvents[ev.Type] || ev.Type == "reset")
	}
	return nil
}

// followAll sigue por SSE los diarios de todos los proyectos en una sola conexión (jigd por red): reconecta con el último cursor
// (Last-Event-ID), renueva el token cuando el flujo pide `reauth` y empieza desde ahora si el cursor ya no sirve.
func (w *Watcher) followAll(ctx context.Context) {
	cursor := ""
	fails, broken, tooOld := 0, 0, 0
	for ctx.Err() == nil {
		fresh, open := cursor == "", false
		started := time.Now()
		next, err := w.JD.StreamAll(ctx, cursor, func() {
			open = true
			w.streaming.Store(true)
			if broken > 0 {
				slog.Info("vivo: el flujo de eventos volvió", "fallos_seguidos", broken)
				broken, tooOld = 0, 0
			}
			if fresh {
				w.nudge("", true) // lo anterior a esta conexión no va a llegar: cada proyecto relee su estado
			}
		}, w.deliver)
		if time.Since(started) >= time.Second || next != cursor && errors.Is(err, jigd.ErrReauth) {
			fails = 0
		}
		cursor = next
		ended := err == nil || errors.Is(err, io.EOF) || errors.Is(err, jigd.ErrReauth)
		if !ended || !open {
			w.streaming.Store(false)
		}
		if jigd.IsGone(err) {
			cursor = ""
		}
		if !ended && ctx.Err() == nil {
			broken++
			obs.BackgroundErrors.Inc("vivo")
			if errors.Is(err, jigd.ErrNoAllStream) {
				if tooOld++; logStreak(tooOld) {
					slog.Error("vivo: sin avisos en vivo por el diario hasta actualizar jigd; mientras, se sondea", "error", err, "fallos_seguidos", broken)
				}
			} else if logStreak(broken) {
				slog.Warn("vivo: flujo de eventos cortado; se reintenta", "error", err, "fallos_seguidos", broken)
			}
		}
		var wait time.Duration
		if !ended || time.Since(started) < time.Second { // no girar en vacío si el servidor corta al instante
			wait = w.streamWait(&fails, err)
		}
		if !backoff.Sleep(ctx, wait) {
			return
		}
	}
}

// follow lee el diario de eventos de un proyecto con long-poll (socket local) y avisa por kick cuando hay algo nuevo.
func (w *Watcher) follow(ctx context.Context, p store.Project, kick chan<- struct{}, following *atomic.Bool) {
	after := int64(-1)
	fails := 0
	for ctx.Err() == nil {
		res, err := w.JD.Events(ctx, p.JigdProject, after, 20000)
		if err != nil {
			following.Store(false)
			if jigd.IsGone(err) {
				after = -1
				continue
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(w.streamWait(&fails, err)):
			}
			continue
		}
		fails = 0
		following.Store(true)
		if after < 0 {
			after = res.Cursor // empezar desde ahora
			continue
		}
		if len(res.Events) > 0 {
			after = res.Cursor
			real := false
			for _, ev := range res.Events {
				real = real || ev.Type != "access"
				if fullEvents[ev.Type] {
					w.force(p.ID)
				}
			}
			if real {
				select {
				case kick <- struct{}{}:
				default:
				}
			}
		}
	}
}

func (w *Watcher) base(p store.Project) string {
	return "/" + url.PathEscape(w.orgSlug(p)) + "/" + url.PathEscape(p.Slug)
}

// fullName es como nombran los avisos al proyecto: «organización/proyecto».
func (w *Watcher) fullName(p store.Project) string { return ui.FullName(w.orgSlug(p), p.Slug) }

// orgSlug es el nombre de la organización del proyecto, para los enlaces de sus avisos. `organizations` no lleva RLS.
func (w *Watcher) orgSlug(p store.Project) string {
	if v, ok := w.slugs.Load(p.OrgID); ok {
		return v.(string)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	org, err := w.Q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return w.OrgSlug
	}
	w.slugs.Store(p.OrgID, org.Slug)
	return org.Slug
}

// Step hace una pasada sobre un proyecto: compara con lo visto y publica lo nuevo.
func (w *Watcher) Step(ctx context.Context, p store.Project) error {
	lider := w.Lider == nil || w.Lider()
	w.mu.Lock()
	if w.state == nil {
		w.state = map[uuid.UUID]*projState{}
	}
	st := w.state[p.ID]
	// Al tomar el relevo, o si la fila pasó a apuntar a otro proyecto de jig, se lee como tras un arranque.
	link := p.JigdProject
	if st == nil || st.lider != lider || st.link != link {
		st = &projState{pending: map[string]bool{}, lider: lider, link: link}
		w.state[p.ID] = st
	}
	w.mu.Unlock()
	if w.takeForced(p.ID) {
		st.nextFull = time.Time{}
	}
	f, err := w.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	sig := signature(f)
	changed := sig != st.sig
	st.sig = sig
	if !lider {
		if changed && w.Bus != nil {
			w.Bus.Send(Signal{Project: p.ID, Kind: "estado", Tx: f.Tip})
		}
		return w.relay(ctx, p, st)
	}
	tipMoved := !st.started || f.Tip > st.lastTip
	starting := !st.started
	if !st.started {
		// Primera vez en este proceso: seguir desde el último land ya registrado; sin historia, desde la punta (no inundar).
		last, _ := w.Q.LastEventTx(ctx, store.LastEventTxParams{ProjectID: &p.ID, Kind: string(notify.KindLand)})
		st.lastTip = uint64(last)
		if st.lastTip == 0 || st.lastTip > f.Tip {
			st.lastTip = f.Tip
		}
		st.started = true
		changed = true
	}
	var stepErr error // lo que falle de la base o del índice se devuelve al final: el bucle espera con retroceso y lo registra
	// Sin lands avisados se sigue desde la punta y landEvents no corre: el índice (del que salen los `fixes`) se pone al día
	// aquí, sin esperar a la pasada de refresco.
	// `jig push` sustituye el @1 de un proyecto recién creado sin mover la punta: al verlo enlazado se vuelve a mirar el índice.
	if f.Tip == 1 && !st.pushed && w.JD.ReceiveOnly(ctx, p.JigdProject) {
		st.pushed, st.indexed = true, false
	}
	if !st.indexed {
		if _, _, err := index.Refresh(ctx, w.Q, w.JD, p); err != nil {
			stepErr = fmt.Errorf("índice: %w", err)
		} else {
			st.indexed = true
		}
	}
	if f.Tip > st.lastTip {
		stepErr = w.landEvents(ctx, p, st, f.Tip)
	}
	// Una subida que entró mientras nadie miraba (un proyecto recién creado, un reinicio) se ve en la punta.
	if starting && st.brought == 0 && st.indexed {
		if r, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(f.Tip)}); err == nil && broughtRow(r) {
			st.brought = f.Tip
		}
	}
	if err := w.historyEvent(ctx, p, st); err != nil {
		stepErr = errors.Join(stepErr, err)
	}
	// El verificador y el tablero se miran cuando algo cambió o cada 15 s: son más caros que `folders`.
	if changed || time.Now().After(st.nextFull) {
		st.nextFull = time.Now().Add(15 * time.Second)
		// Antes que el verificador: así una reversión con aviso de reparación no avisa dos veces.
		if err := w.repairEvents(ctx, p, st); err != nil {
			if errors.Is(err, errChanged) {
				return err
			}
			slog.Debug("vivo: notices", "proyecto", p.Slug, "error", err)
		}
		if err := w.otherTrunkLands(ctx, p, st); err != nil {
			if errors.Is(err, errChanged) {
				return err
			}
			slog.Debug("vivo: troncos congelados", "proyecto", p.Slug, "error", err)
		}
		// Antes que el verificador, que al arrancar cierra los avisos de incidentes que ya no están.
		if err := w.trunkEvents(ctx, p, st); err != nil {
			if errors.Is(err, errChanged) {
				return err
			}
			slog.Debug("vivo: incidentes de otros troncos", "proyecto", p.Slug, "error", err)
		}
		if err := w.verifyEvents(ctx, p, st); err != nil {
			if errors.Is(err, errChanged) {
				return err
			}
			slog.Debug("vivo: verify_status", "proyecto", p.Slug, "error", err)
		}
		if err := w.uncheckedEvents(ctx, p, st); err != nil {
			if errors.Is(err, errChanged) {
				return err
			}
			slog.Debug("vivo: diario", "proyecto", p.Slug, "error", err)
		}
		if err := w.boardEvents(ctx, p, st, f); err != nil {
			if errors.Is(err, errChanged) {
				return err
			}
			slog.Debug("vivo: board", "proyecto", p.Slug, "error", err)
		}
		if err := w.queueEvents(ctx, p, st); err != nil {
			if errors.Is(err, errChanged) {
				return err
			}
			slog.Debug("vivo: queue", "proyecto", p.Slug, "error", err)
		}
		if w.OnState != nil && w.still(ctx, p) == nil {
			w.OnState(ctx, p, tipMoved)
		}
	}
	if w.OnNow != nil {
		w.OnNow(ctx, p, f, st.nowIncident, st.nowApprovals, st.nowHeld)
	}
	if changed && w.Bus != nil {
		w.Bus.Send(Signal{Project: p.ID, Kind: "estado", Tx: f.Tip})
	}
	return stepErr
}

// relay es el paso del suplente: los avisos los escribe el líder, así que repite en su Bus los que aparezcan en la base para
// que las pantallas abiertas contra este proceso se enteren.
func (w *Watcher) relay(ctx context.Context, p store.Project, st *projState) error {
	last, err := w.Q.MaxEventID(ctx, &p.ID)
	if err != nil {
		return err
	}
	if st.started && last > st.lastEvent && w.Bus != nil {
		w.Bus.Send(Signal{Project: p.ID, Cursor: last, Kind: "aviso"})
	}
	st.started, st.lastEvent = true, last
	return nil
}

func signature(f jigd.Folders) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d|%v|%v|%s|%d|%d|%v|", f.Tip, ptr(f.Trunk.Green), ptr(f.Trunk.GreenFull), string(f.Trunk.Incident), f.Trunk.Unverified, f.Trunk.Unfull, f.Trunk.Verifying)
	for _, x := range f.Folders {
		a := ""
		if x.Agent != nil {
			a = *x.Agent
		}
		fmt.Fprintf(&b, "%s:%s:%s:%d:%d:%t:%t;", x.Folder, a, x.State, x.BaseTx, x.Photos, x.Expired, x.RunningSinceMs != nil)
	}
	return b.String()
}

func ptr(p *uint64) uint64 {
	if p == nil {
		return 0
	}
	return *p
}

// responsibleOf es el responsable que jig tiene comprobado para el cambio `tx` (P13); vacío si no lo hay.
func (w *Watcher) responsibleOf(ctx context.Context, p store.Project, tx uint64) string {
	s, err := w.JD.Show(ctx, p.JigdProject, tx)
	if err != nil {
		return ""
	}
	return s.Record.Responsible.VerifiedID()
}

// landEvents publica un evento por cada @N nuevo (los lands entran al resumen por tarea; las reversiones se publican
// desde verify_status con su informe).
func (w *Watcher) landEvents(ctx context.Context, p store.Project, st *projState, tip uint64) error {
	if _, _, err := index.Refresh(ctx, w.Q, w.JD, p); err != nil {
		return fmt.Errorf("índice: %w", err) // st.lastTip no avanza: el próximo paso lo reintenta
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	rows, err := w.Q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(st.lastTip) + 1, Tx_2: int64(tip)})
	if err != nil {
		return fmt.Errorf("lands del tronco: %w", err)
	}
	for i := len(rows) - 1; i >= 0; i-- { // del más viejo al más nuevo
		r := rows[i]
		if broughtRow(r) {
			st.brought, st.broughtSeen = uint64(r.Tx), time.Now()
		}
		if r.Kind != "land" {
			continue
		}
		tx := uint64(r.Tx)
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindLand, Tx: tx, Actor: r.Agent, Task: r.Task,
			Title: "@" + strconv.FormatUint(tx, 10) + " " + mensaje.Titulo(r.Motive), Body: mensaje.Titulo(r.Motive),
			Href: w.base(p) + "/cambio/" + strconv.FormatUint(tx, 10), Key: fmt.Sprintf("land:%s:%d", p.ID, tx),
		}); err != nil && !index.SetAside(ctx, w.Q, p, tx, err) {
			return fmt.Errorf("evento de land @%d: %w", tx, err) // st.lastTip no avanza: se reintenta, y la Key no repite los ya avisados
		}
		if w.OnLand != nil {
			w.OnLand(ctx, p, r.Agent)
		}
		if w.OnTrunkLand != nil && r.LandedAt.Valid {
			w.OnTrunkLand(ctx, p, tx, r.Agent, r.LandedAt.Time)
		}
	}
	st.lastTip = tip
	return nil
}

func (w *Watcher) verifyEvents(ctx context.Context, p store.Project, st *projState) error {
	v, err := w.JD.VerifyFull(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	// Corrida nueva: se guarda para la historia de corridas. Si ya estaba guardada (la vio este proceso antes de reiniciar, o el
	// que atendía antes) no se vuelve a anunciar.
	if v.LastRun != nil && v.LastRun.TimeMs != 0 && v.LastRun.TimeMs != st.lastRunMs {
		st.lastRunMs = v.LastRun.TimeMs
		saved, err := w.Q.ListVerifyRuns(ctx, store.ListVerifyRunsParams{ProjectID: p.ID, Limit: 5})
		if err != nil {
			return err
		}
		known := slices.ContainsFunc(saved, func(r store.VerifyRun) bool { return r.RunMs == v.LastRun.TimeMs })
		// Si no se puede guardar (la fila ya no existe) no sale a ningún webhook.
		if err := w.Q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: p.ID, RunMs: v.LastRun.TimeMs, Ok: v.LastRun.OK, Scope: v.LastRun.Scope, Tip: int64(v.LastRun.Tip), DurationMs: v.LastRun.DurationMs}); err != nil {
			return fmt.Errorf("corrida del verificador: %w", err)
		}
		// Una corrida vieja vista por primera vez es historia, no una novedad.
		if w.OnRun != nil && !known && time.Since(time.UnixMilli(v.LastRun.TimeMs)) < 15*time.Minute {
			w.OnRun(ctx, p, v.LastRun.OK, v.LastRun.Scope, v.LastRun.Tip, v.LastRun.DurationMs)
		}
	}
	st.nowIncident, st.nowHeld = v.Incident, len(v.Held)
	if w.OnVerify != nil {
		defer w.OnVerify(ctx, p, v)
	}
	if !st.incSet && st.trunksRead { // sin saber qué hay en los demás troncos no se cierra nada
		// Primera lectura: un incidente que se cerró mientras nadie miraba ya no vuelve a salir por ningún sitio.
		st.incSet = true
		keep := st.trunkSubjects()
		if v.Incident != nil {
			keep = append(keep, "incidente "+strconv.FormatInt(v.Incident.ID, 10))
		}
		w.Hub.ResolveExcept(ctx, p, notify.KindIncident, keep)
	}
	// El cierre se olvida solo cuando quedó guardado: si falla, sus avisos seguirían abiertos, así que se reintenta.
	if id := st.incidentID; id != 0 && (v.Incident == nil || v.Incident.ID != id) {
		subject := "incidente " + strconv.FormatInt(id, 10)
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncidentClosed, Subject: subject, Resolves: notify.KindIncident,
			Title: "Incidente cerrado en " + w.fullName(p), Href: w.base(p) + "/verificacion", Key: fmt.Sprintf("incidente-cerrado:%s:%d", p.ID, id),
		}); err != nil {
			slog.Warn("vivo: incidente cerrado sin publicar", "proyecto", p.Slug, "incidente", id, "error", err)
		} else {
			st.incidentID = 0
		}
	}
	if v.Incident != nil {
		in := v.Incident
		st.incidentID = in.ID
		actor, human, task := "", "", ""
		if in.Responsible != nil {
			actor, task = in.Responsible.Agent, in.Responsible.Task
		}
		subject := "incidente " + strconv.FormatInt(in.ID, 10)
		title := "Incidente abierto en " + w.fullName(p)
		if in.Reason == reasonFrozenIncident {
			title = frozenTitle(w.fullName(p))
		}
		_, _ = w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncident, Tx: firstTx(in.Suspects), Actor: actor, Task: task, Subject: subject,
			Title: title, Body: short(in.Summary, 280), Href: w.base(p) + "/verificacion",
			Data: map[string]any{"human": human, "tests": in.Tests, "suspects": in.Suspects}, Key: fmt.Sprintf("incidente:%s:%d", p.ID, in.ID),
		})
	}
	w.revertNotices(ctx, p, st, "", v.Reverts)
	w.heldNotices(ctx, p, st, v.Held)
	return nil
}

func (w *Watcher) boardEvents(ctx context.Context, p store.Project, st *projState, f jigd.Folders) error {
	b, err := w.JD.Board(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	st.nowApprovals = b.Approvals.Pending
	// Reparos de revisión abiertos.
	now := map[string]bool{}
	for _, c := range b.Concerns {
		now[c.ID] = true
		actor, human := "", ""
		if rec, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(c.Tx)}); err == nil {
			actor = rec.Agent
			if rec.Human != nil {
				human = *rec.Human
			}
		}
		_, _ = w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindConcern, Tx: c.Tx, Actor: actor, Subject: c.ID,
			Title: c.By + " dejó reparos en @" + strconv.FormatUint(c.Tx, 10), Body: short(c.Text, 400),
			Href: w.base(p) + "/cambio/" + strconv.FormatUint(c.Tx, 10), Data: map[string]any{"human": human, "by": c.By, "responsible": c.Responsible.VerifiedID()},
			Key: fmt.Sprintf("reparo:%s:%s:%d", p.ID, c.ID, c.Tx),
		})
	}
	// Se cierra lo que ya no está abierto en jig. También en la primera lectura: lo que se resolvió con jighub apagado no
	// vuelve a salir por ningún evento.
	if st.concerns == nil || !maps.Equal(st.concerns, now) {
		w.Hub.ResolveExcept(ctx, p, notify.KindConcern, slices.Collect(maps.Keys(now)))
	}
	st.concerns = now
	w.stalledEvents(ctx, p, st, b, f)
	// Aprobaciones pendientes de zona: las de principal y las de los demás troncos, que el tablero no cuenta.
	others, oerr := approvals.Others(ctx, w.JD, p.JigdProject)
	if oerr != nil {
		slog.Debug("vivo: aprobaciones de otros troncos", "proyecto", p.Slug, "error", oerr)
	}
	otherPending := slices.ContainsFunc(others, func(h approvals.Held) bool { return h.Pending() })
	if st.approvSet && b.Approvals.Pending == 0 && len(st.pending) == 0 && !otherPending {
		return nil
	}
	list, err := w.JD.Approvals(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	held := make([]approvals.Held, 0, len(list)+len(others))
	for _, a := range list {
		held = append(held, approvals.Held{Approval: a})
	}
	held = append(held, others...)
	cur := map[string]bool{} // asunto -> sigue pendiente (false: aprobada y entrando, se avisa de cómo acaba)
	byID := make(map[string]approvals.Held, len(held))
	for _, a := range held {
		subject := approvals.Subject(a.Trunk, a.ID)
		byID[subject] = a
		if !a.Pending() {
			continue
		}
		cur[subject] = true
		title := a.ID + " espera aprobación en " + w.fullName(p)
		var data map[string]any
		if a.Trunk != "" {
			title += " (tronco " + a.Trunk + ")"
			data = map[string]any{"tronco": a.Trunk, "aprobacion": a.ID}
		}
		_, _ = w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindApproval, Actor: a.Agent, Task: a.Task, Subject: subject,
			Title: title, Body: short(mensaje.Titulo(a.Motive), 300), Href: w.base(p) + "/aprobaciones", Data: data, Key: pendingKey(p, a),
		})
	}
	if oerr != nil { // sin saber cómo están, los avisos de otros troncos no se cierran
		for subject, waiting := range st.pending {
			if strings.Contains(subject, ":") {
				cur[subject] = waiting
			}
		}
	}
	if !st.approvSet && oerr == nil {
		// Primera lectura de este proceso: una aprobación que se decidió mientras jighub estaba apagado ya no espera a nadie. No se avisa de
		// su decisión (puede ser de hace semanas), pero su aviso de pendiente se cierra.
		st.approvSet = true
		keep := make([]string, 0, len(cur))
		for id := range cur {
			keep = append(keep, id)
		}
		w.Hub.ResolveExcept(ctx, p, notify.KindApproval, keep)
		w.recentDecisions(ctx, p, held, cur)
	}
	for id, wasPending := range st.pending {
		if cur[id] || oerr != nil && strings.Contains(id, ":") {
			continue
		}
		if wasPending {
			w.Hub.Resolve(ctx, p, notify.KindApproval, id)
		}
		a, found := byID[id]
		switch {
		case !found: // salió de la lista (jig solo guarda las últimas decididas): no hay qué contar
		case a.State == "approved": // decidida y entrando: se avisa cuando entre o se bloquee
			cur[id] = false
		default:
			if err := w.decisionEvent(ctx, p, a); err != nil {
				slog.Warn("vivo: aviso de decisión; se reintenta", "proyecto", p.Slug, "error", err)
				cur[id] = false // se sigue vigilando; la Key impide repetirlo
			}
		}
	}
	st.pending = cur
	return nil
}

// stalledEvents avisa una sola vez de cada carpeta ocupada que lleva más de notify.StalledAfter sin foto (`board.folders[].idle_s`)
// y cierra el aviso cuando vuelve la actividad o se libera la carpeta.
func (w *Watcher) stalledEvents(ctx context.Context, p store.Project, st *projState, b jigd.Board, f jigd.Folders) {
	if st.stalled == nil {
		st.stalled = map[string]bool{}
	}
	busy := map[string]jigd.Folder{}
	for _, x := range f.Folders {
		busy[x.Folder] = x
	}
	cur := map[string]bool{}
	for _, bf := range b.Folders {
		if bf.Reported() { // P16: parado es sin actividad y sin comando en marcha
			bf.IdleS = int64(bf.Idle(b.NowMs) / time.Second)
			if bf.Expired && st.stalled["parado:"+bf.Folder] {
				cur["parado:"+bf.Folder] = true // sin señal no se sabe si volvió: el aviso sigue abierto
			}
		}
		if bf.IdleS < int64(notify.StalledAfter/time.Second) {
			continue
		}
		fo, known := busy[bf.Folder]
		if known && fo.State != "busy" {
			continue // la carpeta ya se liberó
		}
		subject := "parado:" + bf.Folder
		cur[subject] = true
		// La clave identifica la parada (la última foto), no el momento en que se mira: reiniciar no repite el aviso.
		since := fo.LastPhotoMs
		if bf.Reported() {
			since = bf.ActiveMs
		}
		if since == 0 {
			since = fo.BusySinceMs
		}
		if since == 0 && b.NowMs > 0 {
			since = (b.NowMs - bf.IdleS*1000) / 600000 * 600000
		}
		agent, where := bf.Agent, " en "+bf.Folder
		if bf.ID != "" && bf.Folder == bf.ID {
			where = "" // la fila de presencia no tiene carpeta que nombrar
		}
		who := agent
		if who == "" {
			who = "Una carpeta"
		}
		body := "Última actividad hace " + duration(bf.IdleS) + "."
		if bf.Task != "" {
			body = "Tarea: " + short(bf.Task, 200) + ". " + body
		}
		if _, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindStalled, Actor: agent, Task: bf.Task, Subject: subject,
			Title: who + " lleva más de " + duration(int64(notify.StalledAfter/time.Second)) + " sin actividad" + where,
			Body:  body, Href: w.base(p) + "/enjambre", Data: map[string]any{"folder": bf.Folder, "responsible": fo.Responsible.VerifiedID()},
			Key: fmt.Sprintf("parado:%s:%s:%d", p.ID, bf.Folder, since),
		}); err != nil {
			slog.Warn("vivo: evento de agente parado", "carpeta", bf.Folder, "error", err)
		}
	}
	if !st.stalledSet {
		// Primera lectura de este proceso: lo que quedó abierto de una parada que ya terminó se cierra.
		st.stalledSet = true
		keep := make([]string, 0, len(cur))
		for k := range cur {
			keep = append(keep, k)
		}
		w.Hub.ResolveExcept(ctx, p, notify.KindStalled, keep)
	} else {
		for subject := range st.stalled {
			if !cur[subject] {
				w.Hub.Resolve(ctx, p, notify.KindStalled, subject)
			}
		}
	}
	st.stalled = cur
}

// duration dice un lapso en segundos como «2 h 13 min» o «45 min».
func duration(s int64) string {
	m := s / 60
	if m < 60 {
		return strconv.FormatInt(m, 10) + " min"
	}
	if m%60 == 0 {
		return strconv.FormatInt(m/60, 10) + " h"
	}
	return strconv.FormatInt(m/60, 10) + " h " + strconv.FormatInt(m%60, 10) + " min"
}

func firstTx(l []uint64) uint64 {
	if len(l) > 0 {
		return l[0]
	}
	return 0
}

// short recorta por caracteres (no por bytes: partir un carácter dejaría texto inválido, que la base rechaza).
func short(s string, n int) string { return clip(s, n) }
