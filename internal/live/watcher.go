package live

import (
	"context"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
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
	"jighub/internal/idioma"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/notify"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
)

// Watcher sigue el diario de jigd y publica los hechos nuevos, leyendo solo lo que cada aviso cambia (lecturas.go). Con el diario
// cortado sondea cada Fast lo que alguien mira (hubo una petición de su franja hace poco, o hay un suscriptor del Bus); lo demás se
// pone al día cuando el flujo vuelve y se retoma donde iba.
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
	// Si falla, se repite la lectura; igual en OnTrunkVerify y OnState.
	OnVerify func(ctx context.Context, p store.Project, v jigd.VerifyFull) error
	// OnTrunkVerify, lo mismo de cada tronco de versión que se conserva (issues cierra los de sus incidentes).
	OnTrunkVerify func(ctx context.Context, p store.Project, trunk string, v jigd.VerifyFull) error
	// OnTrunkClosed se llama con cada tronco de versión ya cerrado, una vez desde que se arranca (issues cierra los de sus
	// incidentes: ya no van a volver a verde). Si falla, se repite en la próxima lectura.
	OnTrunkClosed func(ctx context.Context, p store.Project, trunk string) error
	// OnState se llama cuando cambió algo de lo que dependen las propuestas (una aprobación, un land, un tronco) y en cada repaso,
	// con tipMoved = el tronco avanzó desde la última vez (o es la primera pasada). Propuestas lo usa para resolver las aprobaciones
	// de zona pendientes y recalcular sus comprobaciones.
	OnState func(ctx context.Context, p store.Project, tipMoved bool) error
	// OnRun se llama con cada corrida nueva del verificador (verde o rojo) vista por primera vez y reciente.
	OnRun func(ctx context.Context, p store.Project, ok bool, scope string, tip uint64, durationMs int64)
	// OnNow, si no es nil, recibe en cada paso del líder, y cada pulseEvery aunque no haya novedades, cómo está el proyecto ahora (internal/panorama): `folders`, el
	// incidente abierto, las aprobaciones pendientes en principal y los cambios en rojo sin revertir.
	OnNow func(ctx context.Context, p store.Project, f jigd.Folders, in *jigd.Incident, approvals, held int)
	// OnStill, si no es nil, recibe los proyectos que siguen como los dejó el último OnNow, aunque fuera de otro proceso.
	OnStill func(ctx context.Context, projects []uuid.UUID)
	// OnUpload, si no es nil, recibe el proyecto de jig en el que empezó o terminó una subida; vacío, que pudo perderse el aviso de
	// cualquiera. No debe esperar a nada. Solo vale mientras TellsUploads.
	OnUpload func(jigdProject string)
	// Version es la de este jighub: lo que dejó leído otra se vuelve a leer en el primer repaso.
	Version string
	Fast    time.Duration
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
	running map[uuid.UUID]bool  // filas con su bucle
	wakes   map[uuid.UUID]*wake // el bucle de cada fila y lo que se le ha pedido
	turns   chan struct{}       // reparte las lecturas que pueden esperar (giveTurns)
	round   chan struct{}       // pide comparar las marcas del diario (giveRounds)
	saved   map[uuid.UUID]savedSeen

	marked atomic.Bool // jig da las marcas del diario

	streaming atomic.Bool // el flujo de todos los proyectos está abierto
}

type projState struct {
	// Lo último leído del verificador y del tablero, para OnNow.
	nowIncident           *jigd.Incident
	nowApprovals, nowHeld int

	owe      reads // lo que falta por leer y publicar: se borra al conseguirlo
	tail     diaryTail
	tipMoved bool // el tronco avanzó y OnState todavía no lo sabe
	// Lo último de `folders`, para confirmarlo sin volver a preguntar, y si hay alguien trabajando.
	folders jigd.Folders
	busy    bool
	// Cuándo toca mirar otra vez lo que depende del reloj; cero: nada que esperar.
	boardAt, queueAt, historyAt, pulseAt time.Time
	fullAt                               time.Time       // última lectura entera
	saved                                jigd.DiaryMarks // lo último guardado por saveSeen

	started    bool
	lastTip    uint64
	newsSince  time.Time // sin ningún land avisado y aún sin mirar desde cuál se avisa; cero: ya se sabe
	sig        string    // de las pantallas (signature)
	head       string    // de las pantallas, sin las carpetas (headSignature)
	trunkSig   string    // del tronco (trunkSignature)
	indexed    bool      // el índice del tronco se puso al día al armar este estado
	pushed     bool      // ya se vio enlazado por `jig push` con la punta en @1
	incidentID int64
	pending    map[string]bool // aprobaciones pendientes vistas
	approvSet  bool            // ya se cerraron los avisos de aprobaciones que se decidieron antes de este arranque
	concerns   map[string]bool
	// Avisos de reparación abiertos, las reversiones que cubren y hasta cuándo no preguntar a un jigd que no los tiene.
	repairs        map[string]bool
	covered        map[trunkTx]bool
	byVerifier     map[trunkTx]bool // reversión -> la hizo el verificador (jigd.Show.ByVerifier); se pregunta una vez
	removed        map[trunkTx]int  // reversión -> cuántos archivos quitó; se pregunta una vez
	told           map[trunkTx]bool // reversiones ya publicadas
	noRepairsUntil time.Time
	stalled        map[string]bool // carpetas con aviso de agente parado abierto
	stalledSet     bool            // ya se cerraron los avisos de paradas que terminaron antes de este arranque
	stuck          stuckState      // avisos de cola atascada abiertos (atascado.go)
	lastRunMs      int64
	lider          bool    // con qué papel se armó este estado: al cambiar se empieza de cero
	lastEvent      int64   // suplente: último evento durable repetido al Bus
	link           string  // el nombre de jig con el que se armó
	incSet         bool    // ya se cerraron los avisos de incidentes que terminaron antes de este arranque
	held           *string // reversiones retenidas ya avisadas (retenida.go); nil: todavía sin mirar
	// Incidentes de los demás troncos (congelado.go): el avisado de cada uno y si ya se leyeron.
	trunkIncident map[string]int64
	trunksRead    bool
	trunkClosed   map[string]bool // troncos cerrados de los que ya se avisó a OnTrunkClosed
	trunkSeen     *seenTrunks     // lo último avisado de cada uno (troncos_vistos.go); nil: sin cargar
	diary         *int64          // cursor propio del diario de jig (sincheck.go); nil: todavía sin leer
	diarySeeded   bool            // ya se miró desde dónde seguir según lo guardado
	diarySaved    int64           // el cursor que ya está guardado
	brought       uint64          // último @N de historia subida sin anunciar (historia.go)
	broughtSeen   time.Time
}

// Touch anota que alguien mira el proyecto unos segundos.
func (w *Watcher) Touch(jigdProject string) {
	w.mu.Lock()
	if w.seen == nil {
		w.seen = map[string]time.Time{}
	}
	fresh := time.Since(w.seen[jigdProject]) >= touchFor
	w.seen[jigdProject] = time.Now()
	w.mu.Unlock()
	if fresh {
		w.glance(func(p store.Project) bool { return p.JigdProject == jigdProject })
	}
}

// touchFor es cuánto vale un Touch.
const touchFor = 30 * time.Second

func (w *Watcher) watched(p store.Project) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.watchedLocked(p)
}

func (w *Watcher) watchedLocked(p store.Project) bool {
	return w.Bus != nil && w.Bus.Watching(p.ID) || time.Since(w.seen[p.JigdProject]) < touchFor
}

// Run corre hasta que el contexto termine. Cada proyecto tiene su propio bucle (cada uno dueño de su estado).
//
// El bucle no sondea: espera a que el diario de eventos traiga algo y vuelve a leer lo que ese aviso cambia. Por red hay un solo
// flujo SSE para todos los proyectos (followAll); por el socket, cada bucle sigue el suyo con long-poll (`events` con cursor y
// `wait_ms`).
func (w *Watcher) Run(ctx context.Context) {
	if w.Fast == 0 {
		w.Fast = 3 * time.Second
	}
	w.turns, w.round = make(chan struct{}), make(chan struct{}, 1)
	if w.Bus != nil {
		w.Bus.watchWith(func(id uuid.UUID) { w.glance(func(p store.Project) bool { return p.ID == id }) })
	}
	var wg sync.WaitGroup
	defer wg.Wait() // quien apaga espera a que termine lo que se estaba repartiendo
	w.recall(ctx)
	wg.Add(2)
	go func() { defer wg.Done(); w.giveTurns(ctx) }()
	go func() { defer wg.Done(); w.giveRounds(ctx) }()
	if w.Lider != nil {
		wg.Add(1)
		go func() { defer wg.Done(); w.followLead(ctx) }()
	}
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
		if err == nil {
			w.recheck(projects)
			w.attend(ctx)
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

// recheck despierta los bucles cuya fila ya no es la que seguían (desapareció, quedó en duda, se desligó o es otro proyecto de jig):
// sin avisos de ella no se enterarían hasta el repaso.
func (w *Watcher) recheck(projects []store.Project) {
	now := make(map[uuid.UUID]store.Project, len(projects))
	for _, p := range projects {
		now[p.ID] = p
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for id, l := range w.wakes {
		if cur, ok := now[id]; !ok || moved(l.p, cur) {
			l.ask(readAll, true)
		}
	}
}

// attend despierta los proyectos con una propuesta que espera algo de jighub y no de jig: una unión pedida o una versión que no se
// ha intentado subir a su tronco. Es una sola consulta para todos.
func (w *Watcher) attend(ctx context.Context) {
	if w.OnState == nil || w.Lider != nil && !w.Lider() {
		return
	}
	ids, err := w.Q.ListProjectsWithProposalsToAttend(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("vivo: no se pudo mirar qué propuestas esperan", "error", err)
		}
		return
	}
	for _, id := range ids {
		w.want(id, readState, true)
	}
}

// followLead comprueba todo al tomar el relevo de otro proceso: hasta entonces los avisos los escribía él, y lo que dejó leído
// está en la base.
func (w *Watcher) followLead(ctx context.Context) {
	was := w.Lider()
	for backoff.Sleep(ctx, 2*time.Second) {
		if is := w.Lider(); is != was {
			was = is
			if is {
				w.recall(ctx)
			}
			w.checkAll()
		}
	}
}

// errChanged es que la fila desapareció, quedó en duda o apunta a otro proyecto de jig: su bucle termina.
var errChanged = errors.New("el proyecto de jig de la fila ya no es el que se vigilaba") // idioma: no: registro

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
	if moved(p, cur) {
		return p, errChanged
	}
	return cur, nil
}

// moved dice si la fila, como está ahora, quedó en duda, se desligó o apunta a otro proyecto de jig que el que se seguía.
func moved(was, cur store.Project) bool {
	return cur.JigdDoubtMs != nil || cur.JigdUnlinkedName != nil || cur.JigdProject != was.JigdProject ||
		was.JigdCreatedMs != nil && (cur.JigdCreatedMs == nil || *cur.JigdCreatedMs != *was.JigdCreatedMs)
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

// safeStep corre un paso y convierte un pánico en error: un bug en el procesado de un proyecto no tumba el proceso.
func (w *Watcher) safeStep(ctx context.Context, p store.Project, want wanted) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("pánico en el paso: %v", r) // idioma: no: registro
		}
	}()
	return w.step(ctx, p, want)
}

func (w *Watcher) runProject(ctx context.Context, p store.Project) {
	defer w.stop(p.ID)
	ctx, cancel := context.WithCancel(ctx) // al terminar también deja de seguir el diario
	defer cancel()
	kick := make(chan struct{}, 1)
	l := &loop{kick: kick, following: &w.streaming, every: reviewEvery} // por red hay un solo flujo para todos (followAll)
	w.listen(p, kick)                                                   // antes del primer paso: lo que llegue mientras lee lo vuelve a despertar
	if !w.JD.CanStream() {
		l.following, l.every = new(atomic.Bool), reviewSocket
		go w.follow(ctx, p, l.following) // con su copia: solo usa la fila y el nombre
	}
	now := time.Now()
	l.review, l.deep = now.Add(l.every/2+spread(l.every/2)), now
	if w.remember(p.ID) {
		l.deep = now.Add(spread(deepEvery))
	}
	w.check(func(id uuid.UUID) bool { return id == p.ID })
	var pending wanted // lo pedido que todavía no llegó a un paso
	for {
		turn, ok := w.await(ctx, p, l)
		if !ok {
			return
		}
		pending.add(w.take(p.ID, turn))
		// La fila se relee antes de cada paso.
		cur, err := w.reread(ctx, p)
		if err == nil {
			p.OrgID, p.Slug, p.Name, p.Visibility, p.JigdCreatedMs = cur.OrgID, cur.Slug, cur.Name, cur.Visibility, cur.JigdCreatedMs
			err = w.safeStep(ctx, cur, pending)
			pending = wanted{} // lo que no se consiguió queda anotado en su estado
		}
		l.last = time.Now()
		// El registro cuenta el primer fallo, las potencias de dos y la recuperación.
		switch {
		case errors.Is(err, errChanged):
			return
		case err == nil:
			if l.fails > 0 {
				slog.Info("vivo: el proyecto volvió a responder", "proyecto", p.Slug, "fallos_seguidos", l.fails)
			}
			l.fails = 0
		case ctx.Err() == nil:
			l.fails++
			obs.BackgroundErrors.Inc("vivo")
			if logStreak(l.fails) {
				slog.Warn("vivo: paso fallido; se reintenta con retroceso", "proyecto", p.Slug, "error", err, "fallos_seguidos", l.fails)
			}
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

// deliver reparte un evento del flujo. El diario es solo el aviso: lo que se publica lo lee después cada bucle.
func (w *Watcher) deliver(ev jigd.Event) error {
	switch {
	case ev.Project != "":
		w.hear(ev)
	case ev.Type == "reset": // un hueco que puede ser de cualquiera
		w.checkAll()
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
				w.checkAll() // lo anterior a esta conexión no va a llegar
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

// follow lee el diario de eventos de un proyecto con long-poll (socket local) y reparte lo que llega.
func (w *Watcher) follow(ctx context.Context, p store.Project, following *atomic.Bool) {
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
		if after >= 0 && res.Cursor == after && (res.More || len(res.Events) > 0) { // lo mismo otra vez: pedirlo ya sería un bucle sin pausa
			following.Store(false)
			select {
			case <-ctx.Done():
				return
			case <-time.After(w.streamWait(&fails, nil)):
			}
			continue
		}
		fails = 0
		following.Store(true)
		if after < 0 { // empezar desde ahora: lo anterior no va a llegar
			after = res.Cursor
			w.check(func(id uuid.UUID) bool { return id == p.ID })
			continue
		}
		after = res.Cursor
		for _, ev := range res.Events {
			ev.Project = p.JigdProject
			w.hear(ev)
		}
	}
}

func (w *Watcher) base(p store.Project) string {
	return "/" + url.PathEscape(w.orgSlug(p)) + "/" + url.PathEscape(p.Slug)
}

// destinoDeReparo dice adónde lleva el aviso de un reparo y qué texto enseña. Lo que se revisa en jighub deja en jig solo el
// resultado y el enlace a la revisión (review.jigNote): entonces el aviso abre la revisión, en vez de enseñar la dirección suelta.
func destinoDeReparo(cambio, texto string) (href, cuerpo string) {
	if enlace, ok := strings.CutPrefix(texto, "Con reparos: "); ok && !strings.ContainsAny(enlace, " \n") {
		if _, id, ok := strings.Cut(enlace, cambio+"/revision#rev-"); ok {
			return cambio + "/revision#rev-" + id, ""
		}
	}
	return cambio, texto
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

// Step lee un proyecto entero: compara con lo visto y publica lo nuevo.
func (w *Watcher) Step(ctx context.Context, p store.Project) error {
	return w.step(ctx, p, wanted{reads: readAll, tail: diaryTail{gap: true}})
}

// step hace una pasada sobre un proyecto: lee lo pedido, lo que se debía de antes y lo que venció por reloj, y publica lo nuevo.
// Devuelve lo que falló, que se sigue debiendo: el bucle lo repite con retroceso.
func (w *Watcher) step(ctx context.Context, p store.Project, want wanted) (err error) {
	defer func() {
		if err == nil {
			w.settled(p.ID)
		}
	}()
	lider := w.Lider == nil || w.Lider()
	w.mu.Lock()
	if w.state == nil {
		w.state = map[uuid.UUID]*projState{}
	}
	st := w.state[p.ID]
	// Al tomar el relevo, o si la fila pasó a apuntar a otro proyecto de jig, se lee como tras un arranque.
	link := p.JigdProject
	if st == nil || st.lider != lider || st.link != link {
		st = &projState{pending: map[string]bool{}, lider: lider, link: link, owe: readAll, tail: diaryTail{gap: true}}
		w.state[p.ID] = st
	}
	w.mu.Unlock()
	st.owe |= want.reads
	st.tail.add(want.tail)
	now := time.Now()
	if due(st.boardAt, now) {
		st.owe |= readBoard
	}
	if due(st.queueAt, now) {
		st.owe |= readQueue
	}
	if lider && st.owe == 0 && !want.look && !st.busy { // venció algo que no necesita preguntar a jig
		err := w.historyEvent(ctx, p, st)
		if err != nil {
			st.owe |= readFolders
		}
		w.tellNow(ctx, p, st)
		w.saveSeen(ctx, p, st, want.seen)
		return err
	}
	if st.owe == readAll {
		st.fullAt = now
	}
	f, err := w.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		st.owe |= readFolders
		return err
	}
	st.owe &^= readFolders
	kind, changed := st.screens(f)
	if !lider {
		st.owe = 0
		if changed && w.Bus != nil {
			w.Bus.Send(Signal{Project: p.ID, Kind: kind, Tx: f.Tip})
		}
		return w.relay(ctx, p, st)
	}
	w.compare(st, f, now)
	starting := !st.started
	if !st.started {
		// Primera vez en este proceso: seguir desde el último land ya avisado. Sin saber cuál es no se arranca: se daría por
		// avisado lo que falta.
		last, err := w.Q.LastEventTx(ctx, store.LastEventTxParams{ProjectID: &p.ID, Kind: string(notify.KindLand)})
		if err != nil {
			return fmt.Errorf("último land avisado: %w", err) // idioma: no: registro
		}
		st.lastTip = min(uint64(last), f.Tip)
		if st.lastTip == 0 {
			st.newsSince = newsSince(p, now)
		}
		st.started = true
		changed = true
	}
	var failed error // lo que falle se devuelve al final: el bucle espera con retroceso y lo registra
	// Al día en lands, landEvents no corre: el índice (del que salen los `fixes`) se pone al día aquí, sin esperar a la pasada
	// de refresco.
	// `jig push` sustituye el @1 de un proyecto recién creado sin mover la punta: al verlo enlazado se vuelve a mirar el índice.
	// Solo se pregunta cuando entró algo.
	if f.Tip == 1 && !st.pushed && st.owe&readVerify != 0 && w.JD.ReceiveOnlyNow(ctx, p.JigdProject) {
		st.pushed, st.indexed = true, false
	}
	if !st.indexed {
		if _, _, err := index.Refresh(ctx, w.Q, w.JD, p); err != nil {
			failed = fmt.Errorf("índice: %w", err) // idioma: no: registro
		} else {
			st.indexed = true
		}
	}
	// Sin ningún land avisado (un proyecto nuevo) se avisa desde el primero reciente; sin ninguno, se sigue desde la punta.
	if !st.newsSince.IsZero() && st.indexed {
		first, err := w.Q.FirstLandSince(ctx, store.FirstLandSinceParams{ProjectID: p.ID, Since: pgtype.Timestamptz{Time: st.newsSince, Valid: true}})
		if err != nil {
			failed = errors.Join(failed, fmt.Errorf("primer land sin avisar: %w", err)) // idioma: no: registro
		} else {
			st.lastTip, st.newsSince = f.Tip, time.Time{}
			if first > 0 {
				st.lastTip = min(uint64(first)-1, f.Tip)
			}
		}
	}
	if st.newsSince.IsZero() && f.Tip > st.lastTip {
		failed = errors.Join(failed, w.landEvents(ctx, p, st, f.Tip))
	}
	// Una subida que entró mientras nadie miraba (un proyecto recién creado, un reinicio) se ve en la punta.
	if starting && st.brought == 0 && st.indexed {
		if r, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(f.Tip)}); err == nil && broughtRow(r) {
			st.brought = f.Tip
		}
	}
	if err := w.historyEvent(ctx, p, st); err != nil {
		failed = errors.Join(failed, err)
	}
	for _, x := range []struct {
		what reads
		name string
		read func() error
	}{
		// Antes que el verificador: así una reversión con aviso de reparación no avisa dos veces.
		{readNotices, "avisos de reparación", func() error { return w.repairEvents(ctx, p, st) }}, // idioma: no: registro
		// También antes: el verificador, al arrancar, cierra los avisos de incidentes que ya no están.
		{readTrunks, "otros troncos", func() error { return w.trunkReads(ctx, p, st) }},
		{readVerify, "verificador", func() error { return w.verifyEvents(ctx, p, st) }},
		{readDiary, "diario", func() error { return w.diaryEvents(ctx, p, st) }},
		{readBoard, "tablero", func() error { return w.boardEvents(ctx, p, st, f) }},
		{readApprovals, "aprobaciones", func() error { return w.approvalEvents(ctx, p, st) }},
		{readQueue, "cola", func() error { return w.queueEvents(ctx, p, st) }},
		{readState, "propuestas", func() error { return w.stateEvents(ctx, p, st) }},
	} {
		if st.owe&x.what == 0 {
			continue
		}
		switch err := x.read(); {
		case errors.Is(err, errChanged):
			return err
		case outdated(err): // repetirlo no sirve: se vuelve a preguntar en el repaso
			slog.Warn("vivo: jigd no tiene esta lectura", "proyecto", p.Slug, "lectura", x.name, "error", err)
			st.owe &^= x.what
		case err != nil:
			failed = errors.Join(failed, fmt.Errorf("%s: %w", x.name, err))
		default:
			st.owe &^= x.what
		}
	}
	if failed != nil {
		st.owe |= readFolders // un land o el índice sin terminar se ven en la punta
	}
	w.tellNow(ctx, p, st)
	w.saveSeen(ctx, p, st, want.seen)
	if changed && w.Bus != nil {
		w.Bus.Send(Signal{Project: p.ID, Kind: kind, Tx: f.Tip})
	}
	return failed
}

// newsSince es desde cuándo es novedad lo entrado en un proyecto sin ningún land avisado: desde que está en jighub y, como
// mucho, desde hace un día. Lo anterior es historia.
func newsSince(p store.Project, now time.Time) time.Time {
	since := now.Add(-24 * time.Hour)
	if p.CreatedAt.Time.After(since) {
		since = p.CreatedAt.Time
	}
	if p.JigdCreatedMs != nil && time.UnixMilli(*p.JigdCreatedMs).After(since) {
		since = time.UnixMilli(*p.JigdCreatedMs)
	}
	return since
}

// outdated dice si jigd es anterior a lo que se le pidió.
func outdated(err error) bool {
	var je *jigd.Error
	return errors.As(err, &je) && je.Code == jigd.CodeOutdated
}

func due(at, now time.Time) bool { return !at.IsZero() && !now.Before(at) }

// compare anota lo que se ve en `folders` y pide lo que haya cambiado, venga de un aviso o no.
func (w *Watcher) compare(st *projState, f jigd.Folders, now time.Time) {
	st.folders = f
	if !st.started || f.Tip > st.lastTip {
		st.tipMoved = true
		st.owe |= readVerify | readState
	}
	if sig := trunkSignature(f); sig != st.trunkSig {
		st.trunkSig = sig
		st.owe |= readVerify | readNotices
	}
	st.busy = false
	working := map[string]bool{}
	for _, x := range f.Folders {
		if x.State == "busy" {
			st.busy, working["parado:"+x.Folder] = true, true
		}
	}
	for subject := range st.stalled {
		if !working[subject] { // se liberó la carpeta de una parada avisada
			st.owe |= readBoard
		}
	}
	if st.busy && st.boardAt.IsZero() {
		st.boardAt = now.Add(notify.StalledAfter)
	}
}

// tellNow dice cómo está el proyecto, según lo último leído.
func (w *Watcher) tellNow(ctx context.Context, p store.Project, st *projState) {
	st.pulseAt = time.Time{}
	if w.OnNow != nil {
		w.OnNow(ctx, p, st.folders, st.nowIncident, st.nowApprovals, st.nowHeld)
		st.pulseAt = time.Now().Add(pulseEvery + spread(time.Minute))
	}
}

// stateEvents pone al día las propuestas.
func (w *Watcher) stateEvents(ctx context.Context, p store.Project, st *projState) error {
	if w.OnState == nil {
		return nil
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	if err := w.OnState(ctx, p, st.tipMoved); err != nil {
		return err
	}
	st.tipMoved = false
	return nil
}

// trunkReads mira los troncos que no son el principal: lo que entró en ellos y sus incidentes.
func (w *Watcher) trunkReads(ctx context.Context, p store.Project, st *projState) error {
	res, err := w.JD.Trunks(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	read := time.Now()
	err = errors.Join(w.otherTrunkLands(ctx, p, st, res.Trunks), w.trunkEvents(ctx, p, st, res.Trunks))
	return errors.Join(err, w.saveSeenTrunks(ctx, p, st, read, err == nil))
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

// trunkSignature cambia cuando cambia lo que dice el verificador.
func trunkSignature(f jigd.Folders) string {
	return fmt.Sprintf("%d|%d|%s", ptr(f.Trunk.Green), ptr(f.Trunk.GreenFull), string(f.Trunk.Incident))
}

// signature cambia con todo lo que enseñan las pantallas en vivo, también con cada foto de una carpeta.
// screens dice si lo que enseñan las pantallas cambió desde la última lectura y con qué clase de señal se avisa: «estado» si
// cambió el tronco o su verificación, y FoldersOnly si solo se movieron las carpetas.
func (st *projState) screens(f jigd.Folders) (kind string, changed bool) {
	head, sig := headSignature(f), signature(f)
	kind, changed = "estado", sig != st.sig
	if head == st.head {
		kind = FoldersOnly
	}
	st.sig, st.head = sig, head
	return kind, changed
}

func headSignature(f jigd.Folders) string {
	return fmt.Sprintf("%d|%v|%v|%s|%d|%d|%v|", f.Tip, ptr(f.Trunk.Green), ptr(f.Trunk.GreenFull), string(f.Trunk.Incident), f.Trunk.Unverified, f.Trunk.Unfull, f.Trunk.Verifying)
}

func signature(f jigd.Folders) string {
	var b strings.Builder
	b.WriteString(headSignature(f))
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
		return fmt.Errorf("índice: %w", err) // st.lastTip no avanza: el próximo paso lo reintenta; idioma: no: registro
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	rows, err := w.Q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(st.lastTip) + 1, Tx_2: int64(tip)})
	if err != nil {
		return fmt.Errorf("lands del tronco: %w", err) // idioma: no: registro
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
			return fmt.Errorf("evento de land @%d: %w", tx, err) // st.lastTip no avanza: se reintenta, y la Key no repite los ya avisados; idioma: no: registro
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

func (w *Watcher) verifyEvents(ctx context.Context, p store.Project, st *projState) (failed error) {
	v, err := w.JD.VerifyFull(ctx, p.JigdProject)
	if err != nil {
		return err
	}
	if err := w.still(ctx, p); err != nil {
		return err
	}
	failed = w.recordRun(ctx, p, st, v.LastRun)
	st.nowIncident, st.nowHeld = v.Incident, len(v.Held)
	if w.OnVerify != nil {
		defer func() { failed = errors.Join(failed, w.OnVerify(ctx, p, v)) }()
	}
	if !st.incSet && st.trunksRead { // sin saber qué hay en los demás troncos no se cierra nada
		// Primera lectura: un incidente que se cerró mientras nadie miraba ya no vuelve a salir por ningún sitio.
		keep := st.trunkSubjects()
		if v.Incident != nil {
			keep = append(keep, "incidente "+strconv.FormatInt(v.Incident.ID, 10))
		}
		w.Hub.ResolveExcept(ctx, p, notify.KindIncident, keep)
		if err := w.closeLostIncidents(ctx, p, keep); err != nil {
			failed = errors.Join(failed, err)
		} else {
			st.incSet = true
		}
	}
	// El cierre se olvida solo cuando quedó guardado: si falla, sus avisos seguirían abiertos, así que se reintenta.
	if id := st.incidentID; id != 0 && (v.Incident == nil || v.Incident.ID != id) {
		if err := w.closeIncident(ctx, p, "", id); err != nil {
			failed = errors.Join(failed, err)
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
			title = frozenTitle(ctx, w.fullName(p))
		}
		_, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindIncident, Tx: firstTx(in.Suspects), Actor: actor, Task: task, Subject: subject,
			Title: title, Body: short(in.Summary, 280), Href: w.base(p) + "/incidentes/" + strconv.FormatInt(in.ID, 10),
			Data: map[string]any{"human": human, "tests": in.Tests, "suspects": in.Suspects}, Key: fmt.Sprintf("incidente:%s:%d", p.ID, in.ID),
		})
		failed = errors.Join(failed, err)
	}
	return errors.Join(failed, w.revertNotices(ctx, p, st, "", v.Reverts), w.heldNotices(ctx, p, st, v.Held))
}

// recordRun guarda una corrida nueva para la historia de corridas y la anuncia. Si ya estaba guardada (la vio este proceso
// antes de reiniciar, o el que atendía antes) no se vuelve a anunciar; solo se da por vista cuando quedó guardada.
func (w *Watcher) recordRun(ctx context.Context, p store.Project, st *projState, run *jigd.LastRun) error {
	if run == nil || run.TimeMs == 0 || run.TimeMs == st.lastRunMs {
		return nil
	}
	saved, err := w.Q.ListVerifyRuns(ctx, store.ListVerifyRunsParams{ProjectID: p.ID, Limit: 5})
	if err != nil {
		return fmt.Errorf("corridas del verificador: %w", err) // idioma: no: registro
	}
	known := slices.ContainsFunc(saved, func(r store.VerifyRun) bool { return r.RunMs == run.TimeMs })
	// Si no se puede guardar (la fila ya no existe) no sale a ningún webhook.
	if err := w.Q.RecordVerifyRun(ctx, store.RecordVerifyRunParams{ProjectID: p.ID, RunMs: run.TimeMs, Ok: run.OK, Scope: run.Scope, Tip: int64(run.Tip), DurationMs: run.DurationMs}); err != nil {
		return fmt.Errorf("corrida del verificador: %w", err) // idioma: no: registro
	}
	st.lastRunMs = run.TimeMs
	// Una corrida vieja vista por primera vez es historia, no una novedad.
	if w.OnRun != nil && !known && time.Since(time.UnixMilli(run.TimeMs)) < 15*time.Minute {
		w.OnRun(ctx, p, run.OK, run.Scope, run.Tip, run.DurationMs)
	}
	return nil
}

func (w *Watcher) boardEvents(ctx context.Context, p store.Project, st *projState, f jigd.Folders) (failed error) {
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
		rec, err := w.Q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(c.Tx)})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			// Publicado sin autor no se repite: quien responde de él no se enteraría. Se reintenta.
			failed = errors.Join(failed, fmt.Errorf("de quién es @%d: %w", c.Tx, err)) // idioma: no: registro
			continue
		}
		if err == nil {
			actor = rec.Agent
			if rec.Human != nil {
				human = *rec.Human
			}
		}
		href, texto := destinoDeReparo(w.base(p)+"/cambio/"+strconv.FormatUint(c.Tx, 10), c.Text)
		_, err = w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindConcern, Tx: c.Tx, Actor: actor, Subject: c.ID,
			Title: c.By + " dejó reparos en @" + strconv.FormatUint(c.Tx, 10), Body: short(texto, 400),
			Href: href, Data: map[string]any{"human": human, "by": c.By, "responsible": c.Responsible.VerifiedID()},
			Key: fmt.Sprintf("reparo:%s:%s:%d", p.ID, c.ID, c.Tx),
		})
		failed = errors.Join(failed, err)
	}
	// Se cierra lo que ya no está abierto en jig. También en la primera lectura: lo que se resolvió con jighub apagado no
	// vuelve a salir por ningún evento.
	if st.concerns == nil || !maps.Equal(st.concerns, now) {
		w.Hub.ResolveExcept(ctx, p, notify.KindConcern, slices.Collect(maps.Keys(now)))
	}
	st.concerns = now
	return errors.Join(failed, w.stalledEvents(ctx, p, st, b, f))
}

// approvalEvents avisa de las aprobaciones pendientes de zona, las del principal y las de los demás troncos, que el tablero no
// cuenta, y de cómo acaban.
func (w *Watcher) approvalEvents(ctx context.Context, p store.Project, st *projState) (failed error) {
	if st.owe&readBoard != 0 {
		return errors.New("falta el tablero, que dice cuántas hay") // idioma: no: registro
	}
	others, oerr := approvals.Others(ctx, w.JD, p.JigdProject)
	if oerr != nil {
		failed = fmt.Errorf("de otros troncos: %w", oerr) // idioma: no: registro
	}
	otherPending := slices.ContainsFunc(others, func(h approvals.Held) bool { return h.Pending() })
	if st.approvSet && st.nowApprovals == 0 && len(st.pending) == 0 && !otherPending {
		return failed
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
		id, trunk, project := a.ID, a.Trunk, w.fullName(p)
		say := inEachLanguage(ctx, func(c context.Context) string {
			if trunk != "" {
				return textos.ZonaAvisoEsperaTronco.T(c, id, project, trunk)
			}
			return textos.ZonaAvisoEspera.T(c, id, project)
		})
		var data map[string]any
		if a.Trunk != "" {
			data = map[string]any{"tronco": a.Trunk, "aprobacion": a.ID}
		}
		_, err := w.Hub.Publish(ctx, notify.Event{
			Project: p, OrgSlug: w.orgSlug(p), Kind: notify.KindApproval, Actor: a.Agent, Task: a.Task, Subject: subject,
			Title: say[idioma.ES].Title, Wordings: say, Body: short(mensaje.Titulo(a.Motive), 300), Href: w.base(p) + "/aprobaciones", Data: data, Key: pendingKey(p, a),
		})
		failed = errors.Join(failed, err)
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
		keep := make([]string, 0, len(cur))
		for id := range cur {
			keep = append(keep, id)
		}
		w.Hub.ResolveExcept(ctx, p, notify.KindApproval, keep)
		if err := w.recentDecisions(ctx, p, held, cur); err != nil {
			failed = errors.Join(failed, err)
		} else {
			st.approvSet = true
		}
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
				failed = errors.Join(failed, fmt.Errorf("aviso de decisión: %w", err)) // idioma: no: registro
				cur[id] = false                                                        // se sigue vigilando; la Key impide repetirlo
			}
		}
	}
	st.pending = cur
	return failed
}

// stalledEvents avisa una sola vez de cada carpeta ocupada que lleva más de notify.StalledAfter sin foto (`board.folders[].idle_s`)
// y cierra el aviso cuando vuelve la actividad o se libera la carpeta. Deja en st.boardAt cuándo hay que volver a mirar.
func (w *Watcher) stalledEvents(ctx context.Context, p store.Project, st *projState, b jigd.Board, f jigd.Folders) (failed error) {
	var next time.Duration // cero: nadie trabajando
	again := func(d time.Duration) {
		if next == 0 || d < next {
			next = d
		}
	}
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
				again(alertEvery)
			}
		}
		fo, known := busy[bf.Folder]
		if known && fo.State != "busy" {
			continue // la carpeta ya se liberó
		}
		if left := notify.StalledAfter - time.Duration(bf.IdleS)*time.Second; left > 0 {
			again(left + time.Second)
			continue
		}
		again(alertEvery)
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
			failed = errors.Join(failed, fmt.Errorf("agente parado en %s: %w", bf.Folder, err)) // idioma: no: registro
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
	st.boardAt = time.Time{}
	if next > 0 {
		st.boardAt = time.Now().Add(next)
	}
	return failed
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

// inEachLanguage es el título de un aviso que va a varias personas, dicho en cada idioma (notify.Event.Wordings).
func inEachLanguage(ctx context.Context, title func(context.Context) string) map[idioma.Lengua]notify.Wording {
	out := map[idioma.Lengua]notify.Wording{}
	for _, l := range []idioma.Lengua{idioma.EN, idioma.ES} {
		out[l] = notify.Wording{Title: title(idioma.Con(ctx, string(l)))}
	}
	return out
}
