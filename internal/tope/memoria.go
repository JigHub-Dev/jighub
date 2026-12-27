package tope

// Reparto de la memoria entre los trabajos pesados. Los huecos (Pool) acotan cuántos corren a la vez de una clase, pero varias
// clases llenas a la vez pasan del límite del proceso y el sistema lo mata. Aquí cada trabajo pesado pide, antes de empezar, los
// bytes que calcula que va a usar, sobre un total común.
//
// Se usa así, una sola vez por petición y en la puerta del trabajo (no dentro de sus piezas):
//
//	ctx, release, err := tope.Heavy.Reserve(ctx, bytes) // bytes: el pico, con las copias que haga (no solo lo que lee)
//	if err != nil {
//		return err // *MemoryError: la web y la API contestan 503 con Retry-After, o 413 si no cabrá nunca
//	}
//	defer release()
//
// Pedir otra vez con ese ctx no toma nada: nadie se espera a sí mismo. Por eso quien pide por fuera tiene que pedir lo que
// cueste TODO lo de dentro. Una llamada interna que no herede el contexto se lo lleva con Carry.
//
// Nunca se espera memoria con un candado, una transacción o una conexión tomada: ahí se usa TryReserve, que no espera.

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	memoryWait     = 2 * time.Second // una petición no hace cola más que esto
	backgroundWait = 2 * time.Minute // las tareas propias no tienen a nadie delante
	defaultBudget  = 350 << 20       // sin límite conocido: lo que cabe en el servidor de 768 MB de la instalación
)

// Heavy es el reparto de todo el proceso. main lo ajusta con SetTotal al arrancar.
var Heavy = NewMemory(autoBudget())

// Memory reparte un total de bytes: una cuarta parte es de las tareas de fondo y el resto, el fondo de las peticiones. Ahí una
// cuenta (o un visitante sin ella) no pasa de un tercio del total. Lo que pide más que eso es un trabajo grande: cabe si cabe en
// el fondo, corre de uno en uno en todo el servidor y las cuentas se turnan (quien espera su turno no lo pierde si reintenta
// pronto, y quien acaba se pone a la cola). Solo es «demasiado grande» lo que no cabe en todo el fondo. Los visitantes sin cuenta
// comparten además un fondo de un quinto; uno de sus trabajos que no cabe en él corre cuando no hay otro suyo. Sus búsquedas van
// en otro fondo (ForSearch, VisitorSearchRoom): así una página de visitante que se lee despacio no deja sin buscar a otro, y
// las búsquedas tampoco sin páginas.
type Memory struct {
	mu                sync.Mutex
	total             int64
	used, back, anons int64 // used: peticiones; back: fondo
	by                map[uuid.UUID]int64
	searching         int64         // lo de las búsquedas sin cuenta, que va aparte de anons
	huge              bool          // hay un trabajo grande en marcha
	turns             []turn        // cuentas que esperan el grande, en orden de llegada
	drain             int64         // lo que los trabajos corrientes dejan libre para el grande que espera sitio
	freed             chan struct{} // se cierra y se renueva cada vez que alguien suelta
	patience          time.Duration // lo que hace cola una petición; 0: memoryWait
	busy, tooBig      atomic.Uint64
	warned            atomic.Int64
}

type searchKey struct{}

// ForSearch marca lo que se aparte con este contexto como una búsqueda: la de una visita sin sesión va en el fondo de las
// búsquedas y no en el de sus demás trabajos.
func ForSearch(ctx context.Context) context.Context { return context.WithValue(ctx, searchKey{}, true) }

// VisitorSearchRoom es lo que apartan a la vez las búsquedas sin cuenta: un cuarto del total. Siempre entra una.
func (m *Memory) VisitorSearchRoom() int64 { return m.Total() / 4 }

// Weight es una operación pesada con lo menos y lo más que aparta.
type Weight struct {
	Name     string
	Min, Max int64
}

// NewMemory arma un reparto de total bytes.
func NewMemory(total int64) *Memory {
	return &Memory{total: max(total, 1), by: map[uuid.UUID]int64{}, freed: make(chan struct{})}
}

// SetTotal fija el total; 0 o menos deja el calculado. Se llama al arrancar.
func (m *Memory) SetTotal(total int64) {
	if total > 0 {
		m.mu.Lock()
		m.total = total
		m.mu.Unlock()
	}
}

// turn es el puesto de una cuenta en la cola del trabajo grande: se guarda un rato para que reintentar no sea volver al final.
type turn struct {
	who   uuid.UUID
	until time.Time
}

const turnKeep = 8 * time.Second

// anonTurn es el turno de todos los visitantes sin cuenta: cuentan como una sola, así muchas direcciones no copan la cola.
var anonTurn = uuid.NewSHA1(uuid.NameSpaceOID, []byte("tope: visitantes"))

// Max es lo más que puede pedir un trabajo: el fondo entero de las peticiones.
func (m *Memory) Max() int64 {
	total := m.Total()
	return total - total/4
}

// BudgetFor es el total que se reparte, si no se fija a mano, en un servicio con ese GOMEMLIMIT (0: sin él), ese límite de
// memoria y esos procesos hijos. Es la cuenta del arranque: autoBudget y luego SetAside.
func BudgetFor(goLimit, limit, children int64) int64 {
	m := NewMemory(budget(goLimit, limit))
	m.setAside(children, limit)
	return m.Total()
}

// MinTotal deja sitio para todas las rutas pesadas aunque el límite del servicio sea corto (lo comprueba
// web.TestEveryHeavyWorkFits). El arranque no acepta menos.
const MinTotal = 192 << 20

// SetAside cuenta lo que pueden ocupar procesos hijos (el pintor): el MemoryMax de systemd es de toda la unidad. Con un límite
// conocido, el reparto no pasa de lo que dejan libre las memorias, los cuerpos y los hijos (reparto.go).
func (m *Memory) SetAside(children int64) { m.setAside(children, Limit()) }

// Limit es el MemoryMax que manda sobre este proceso; 0 si no hay ninguno.
func Limit() int64 { return cgroupLimit("/proc/self/cgroup", "/sys/fs/cgroup") }

func (m *Memory) setAside(children, limit int64) {
	if limit <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.total = min(m.total, max(unclaimed(limit)-children, MinTotal))
}

// Total es el presupuesto en bytes.
func (m *Memory) Total() int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.total
}

// MemoryError es la negativa: no hay sitio ahora (vale reintentar) o el trabajo no cabrá nunca.
type MemoryError struct{ TooBig bool }

func (e *MemoryError) Error() string {
	if e.TooBig {
		return "tope: el trabajo no cabe en la memoria que le toca" // idioma: no (va al registro)
	}
	return "tope: no hay memoria libre para otro trabajo pesado" // idioma: no (va al registro)
}

// Texto es lo que se le dice a la persona, en los dos idiomas.
func (e *MemoryError) Texto() idioma.Texto {
	if e.TooBig {
		return textos.EnjambreParteMemNoCabe
	}
	return textos.EnjambreParteMemOcupado
}

// UserMessage es lo que se le dice a la persona, en español: lo que leen la API y los agentes. La web usa UserMessageIn.
func (e *MemoryError) UserMessage() string { return e.Texto().En(idioma.ES) }

// UserMessageIn es UserMessage en el idioma de ctx.
func (e *MemoryError) UserMessageIn(ctx context.Context) string { return e.Texto().T(ctx) }

// Status es el estado HTTP de la negativa.
func (e *MemoryError) Status() int {
	if e.TooBig {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusServiceUnavailable
}

// SetHeader anuncia cuándo reintentar, si vale la pena.
func (e *MemoryError) SetHeader(h http.Header) {
	if !e.TooBig {
		h.Set("Retry-After", "5")
	}
}

type reservedKey struct{}

// reservation es lo que una petición tiene apartado; got y huge, con m.mu tomado.
type reservation struct {
	done        atomic.Bool
	who         uuid.UUID
	known, anon bool
	got         int64
	search      bool // su parte va en el fondo de las búsquedas sin cuenta
	huge        bool // tiene el turno del trabajo grande
	yielded     bool // cedió para siempre (Yield): lo que le queda es lo que tiene cargado
}

// Yield es para antes de esperar a otro (jig): deja el turno del trabajo grande y, de lo apartado, se queda con keep como
// mucho (lo que siga teniendo cargado). Lo que se queda sigue contando hasta el release.
func (m *Memory) Yield(ctx context.Context, keep int64) {
	r, ok := ctx.Value(reservedKey{}).(*reservation)
	if !ok {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.done.Load() {
		return
	}
	r.yielded = true
	m.cede(r, keep)
	// Lo que queda de una búsqueda ya no busca: si cabe en el fondo de los demás trabajos sin cuenta, pasa a él y deja entrar a
	// la búsqueda siguiente; si no cabe, se queda donde está.
	if r.search && m.anons+r.got <= m.total/5 {
		m.searching -= r.got
		m.anons += r.got
		r.search = false
	}
}

// cede suelta el turno del grande y lo que pase de keep; con m.mu tomado.
func (m *Memory) cede(r *reservation, keep int64) {
	if r.huge {
		r.huge, m.huge = false, false
	}
	if keep = max(keep, 0); keep < r.got {
		m.giveBack(r, r.got-keep)
		r.got = keep
	}
	m.wake()
}

// slowAnswer es lo que Await espera sin ceder nada: un jig sano contesta antes, y ceder por cada lectura dejaría que otro
// trabajo grande se llevara el turno a mitad de este.
const slowAnswer = 200 * time.Millisecond

// Await es Yield con vuelta, para una lectura a jig en medio de la preparación: corre ask y, si tarda, suelta el turno del
// trabajo grande y se queda con keep como mucho mientras dura. Al contestar recupera lo que tenía, sin esperar (quien llama
// puede tener cerrojos puestos); si ya no cabe devuelve *MemoryError en lugar de lo que diera ask, lo apartado se queda en keep
// hasta el release y quien llama no sigue. Sin reserva, o después de un Yield, solo corre ask. Una a la vez por reserva.
func (m *Memory) Await(ctx context.Context, keep int64, ask func() error) error {
	r, ok := ctx.Value(reservedKey{}).(*reservation)
	if !ok {
		return ask()
	}
	var got int64 // lo que tenía al ceder
	var huge, ceded, back bool
	late := time.AfterFunc(slowAnswer, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if back || r.done.Load() || r.yielded {
			return
		}
		got, huge, ceded = r.got, r.huge, true
		m.cede(r, keep)
	})
	defer late.Stop()
	err := ask()
	m.mu.Lock()
	back = true
	fits := !ceded || r.done.Load() || m.retake(r, got, huge)
	m.mu.Unlock()
	if !fits {
		m.refuse(false, got)
		return &MemoryError{}
	}
	return err
}

// retake devuelve a r los got bytes (y el turno del grande, si lo tenía) que soltó en Await, con las mismas condiciones que al
// pedirlos; con m.mu tomado.
func (m *Memory) retake(r *reservation, got int64, huge bool) bool {
	n := got - r.got
	if n == 0 && !huge {
		return true
	}
	if !r.known {
		if m.back+n > m.total/4 {
			return false
		}
	} else {
		pool, share := m.total-m.total/4, m.total/3
		if r.search { // sigue buscando: vuelve a su fondo, con las condiciones de ese fondo
			if m.searching != r.got && m.searching+n > m.total/4 {
				return false
			}
		} else if r.anon && m.anons != r.got && m.anons+n > m.total/5 {
			return false
		}
		if huge {
			if m.huge || m.by[r.who]-r.got >= share/2 || m.used+n > pool {
				return false
			}
		} else if m.by[r.who]+n > share || m.used+n+m.drain > pool {
			return false
		}
	}
	m.take(r.who, r.known, r.anon && !r.search, n)
	if r.search {
		m.searching += n
	}
	r.got = got
	if huge {
		r.huge, m.huge = true, true
	}
	return true
}

// Reserve aparta bytes para quien hace la petición (ver Who). Espera poco: si no hay sitio devuelve *MemoryError, y si la petición
// se cancela, el error del contexto. release se llama siempre que no haya error, y da igual llamarlo dos veces. El ctx devuelto
// recuerda la reserva: pedir otra vez con él no toma nada.
func (m *Memory) Reserve(ctx context.Context, bytes int64) (context.Context, func(), error) {
	wait := m.requestWait()
	if _, known, _ := Who(ctx); !known {
		wait = backgroundWait
	}
	return m.reserve(ctx, bytes, wait)
}

func (m *Memory) requestWait() time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.patience > 0 {
		return m.patience
	}
	return memoryWait
}

// SetWaitForTest cambia lo que una petición hace cola sin memoria y devuelve cómo dejarlo. Solo para pruebas.
func (m *Memory) SetWaitForTest(d time.Duration) (restore func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.patience
	m.patience = d
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.patience = old
	}
}

// ReserveWithin es Reserve con la espera que diga quien llama: para lo que alguien pidió a propósito y vale la pena aguardar
// (unir). Mientras espera, lo corriente deja de ocuparle el sitio.
func (m *Memory) ReserveWithin(ctx context.Context, bytes int64, wait time.Duration) (context.Context, func(), error) {
	return m.reserve(ctx, bytes, wait)
}

// TryReserve es Reserve sin espera: para quien ya tiene un candado, una transacción o una conexión y no puede quedarse parado.
func (m *Memory) TryReserve(ctx context.Context, bytes int64) (context.Context, func(), error) {
	return m.reserve(ctx, bytes, 0)
}

// Lend aparta bytes para un trabajo del servidor que dura horas y los toma y suelta por tandas (importar, migrar): no se cuentan
// en la parte de nadie ni hacen sitio para el trabajo grande. Espera lo que dure ctx. Quien llama acota cuántos hay a la vez y
// suelta antes de esperar a la red.
func (m *Memory) Lend(ctx context.Context, bytes int64) (release func(), err error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		m.mu.Lock()
		if pool := m.total - m.total/4; bytes > pool {
			m.mu.Unlock()
			m.refuse(true, bytes)
			return nil, &MemoryError{TooBig: true}
		} else if m.used+bytes+m.drain <= pool {
			m.used += bytes
			m.mu.Unlock()
			return sync.OnceFunc(func() {
				m.mu.Lock()
				defer m.mu.Unlock()
				m.used -= bytes
				m.wake()
			}), nil
		}
		freed := m.freed
		m.mu.Unlock()
		select {
		case <-freed:
		case <-ctx.Done():
		}
	}
}

// TryLend es Lend sin espera: para quien ya tiene una reserva y no puede quedarse parado pidiendo más.
func (m *Memory) TryLend(bytes int64) (release func(), ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if bytes < 0 || m.used+bytes+m.drain > m.total-m.total/4 {
		return nil, false
	}
	m.used += bytes
	return sync.OnceFunc(func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.used -= bytes
		m.wake()
	}), true
}

// Carry pasa a `to` la reserva de `from`: para una llamada interna que no hereda el contexto de quien ya pidió.
func Carry(from, to context.Context) context.Context {
	if r, ok := from.Value(reservedKey{}).(*reservation); ok {
		return context.WithValue(to, reservedKey{}, r)
	}
	return to
}

func (m *Memory) reserve(ctx context.Context, bytes int64, wait time.Duration) (context.Context, func(), error) {
	if r, ok := ctx.Value(reservedKey{}).(*reservation); ok && !r.done.Load() {
		return ctx, func() {}, nil
	}
	who, known, anon := Who(ctx)
	bytes = max(bytes, 0)
	place := who
	if anon {
		place = anonTurn
	}
	search := anon && ctx.Value(searchKey{}) != nil
	var timeout <-chan time.Time
	draining := false // este es el grande que hace sitio
	// quit sale sin reserva; con keep falso, además, deja su puesto en la cola.
	quit := func(keep bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if draining {
			m.drain = 0
			m.wake()
		}
		if !keep {
			m.turns = slices.DeleteFunc(m.turns, func(t turn) bool { return t.who == place })
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			quit(false)
			return ctx, nil, err
		}
		m.mu.Lock()
		got, huge, fits := bytes, false, false
		if !known { // tarea propia: si pide más que su parte, corre sola en ella
			got = min(bytes, m.total/4)
			fits = m.back+got <= m.total/4
		} else {
			pool, share := m.total-m.total/4, m.total/3
			if bytes > pool {
				m.mu.Unlock()
				m.refuse(true, bytes)
				return ctx, nil, &MemoryError{TooBig: true}
			}
			anonFits := !anon || m.anons == 0 || m.anons+got <= m.total/5
			if search {
				anonFits = m.searching == 0 || m.searching+got <= m.total/4
			}
			if huge = got > share; huge {
				// Quien ya tiene apartado medio máximo (lo que dejó al ceder el turno, u otros trabajos) no lo toma: acumularía el fondo
				// entero. Con menos sí, o una cuenta siempre ocupada con poco no llegaría nunca.
				first := m.by[who] < share/2 && m.queue(place) == 0
				fits = !m.huge && first && anonFits && m.used+got <= pool
				// Solo si lo único que falta es sitio: entonces los corrientes dejan de ocuparlo. Con el cupo de los visitantes ocupado
				// no entraría aunque se vaciaran.
				if !fits && first && !m.huge && anonFits && wait > 0 {
					draining, m.drain = true, got
				} else if !fits && draining {
					draining, m.drain = false, 0
					m.wake()
				}
			} else {
				fits = anonFits && m.by[who]+got <= share && m.used+got+m.drain <= pool
			}
		}
		if fits {
			m.take(who, known, anon && !search, got)
			if search {
				m.searching += got
			}
			if huge {
				m.huge = true
				m.turns = m.turns[1:]
				if draining {
					m.drain = 0
				}
			}
			m.mu.Unlock()
			r := &reservation{who: who, known: known, anon: anon, search: search, got: got, huge: huge}
			release := sync.OnceFunc(func() {
				r.done.Store(true)
				m.mu.Lock()
				defer m.mu.Unlock()
				m.giveBack(r, r.got)
				if r.huge {
					m.huge = false
				}
				m.wake()
			})
			return context.WithValue(ctx, reservedKey{}, r), release, nil
		}
		freed := m.freed
		m.mu.Unlock()
		if wait <= 0 {
			m.refuse(false, bytes)
			return ctx, nil, &MemoryError{}
		}
		if timeout == nil {
			t := time.NewTimer(wait)
			defer t.Stop()
			timeout = t.C
		}
		select {
		case <-freed:
		case <-timeout:
			quit(true)
			m.refuse(false, bytes)
			return ctx, nil, &MemoryError{}
		case <-ctx.Done():
			quit(false)
			return ctx, nil, ctx.Err()
		}
	}
}

// queue apunta a who en la cola del grande (o le renueva el puesto) y dice cuántos tiene delante; con m.mu tomado.
func (m *Memory) queue(who uuid.UUID) int {
	now := time.Now()
	m.turns = slices.DeleteFunc(m.turns, func(t turn) bool { return now.After(t.until) })
	i := slices.IndexFunc(m.turns, func(t turn) bool { return t.who == who })
	if i < 0 {
		i = len(m.turns)
		m.turns = append(m.turns, turn{who: who})
	}
	m.turns[i].until = now.Add(turnKeep)
	return i
}

// wake despierta a quien espera; con m.mu tomado.
func (m *Memory) wake() {
	close(m.freed)
	m.freed = make(chan struct{})
}

// giveBack resta n de lo que apartó r; con m.mu tomado.
func (m *Memory) giveBack(r *reservation, n int64) {
	m.take(r.who, r.known, r.anon && !r.search, -n)
	if r.search {
		m.searching -= n
	}
}

// take suma (o resta) n a las cuentas; con m.mu tomado.
func (m *Memory) take(who uuid.UUID, known, anon bool, n int64) {
	if !known {
		m.back += n
		return
	}
	m.used += n
	if anon {
		m.anons += n
	}
	if m.by[who] += n; m.by[who] <= 0 {
		delete(m.by, who)
	}
}

// refuse cuenta la negativa y la anota en el registro, como mucho una vez cada diez segundos.
func (m *Memory) refuse(tooBig bool, bytes int64) {
	if tooBig {
		m.tooBig.Add(1)
	} else {
		m.busy.Add(1)
	}
	now := time.Now().Unix()
	if last := m.warned.Load(); now-last >= 10 && m.warned.CompareAndSwap(last, now) {
		slog.Warn("trabajo pesado rechazado por memoria", "no_cabe", tooBig, "pedido_mb", bytes>>20, "total_mb", m.Total()>>20,
			"sin_sitio_desde_el_arranque", m.busy.Load(), "no_caben_desde_el_arranque", m.tooBig.Load())
	}
}

// WriteMetrics implementa obs.Collector.
func (m *Memory) WriteMetrics(w io.Writer) {
	m.mu.Lock()
	total, used, back := m.total, m.used, m.back
	m.mu.Unlock()
	fmt.Fprintf(w, "# HELP jighub_heavy_memory_bytes Presupuesto de memoria de los trabajos pesados.\n# TYPE jighub_heavy_memory_bytes gauge\njighub_heavy_memory_bytes %d\n", total)                                                                                                // idioma: no (métricas)
	fmt.Fprintf(w, "# HELP jighub_heavy_memory_used_bytes Memoria apartada ahora por los trabajos pesados.\n# TYPE jighub_heavy_memory_used_bytes gauge\njighub_heavy_memory_used_bytes{part=\"request\"} %d\njighub_heavy_memory_used_bytes{part=\"background\"} %d\n", used, back) // idioma: no (métricas)
	fmt.Fprintf(w, "# HELP jighub_heavy_rejected_total Trabajos pesados rechazados por memoria.\n# TYPE jighub_heavy_rejected_total counter\njighub_heavy_rejected_total{reason=\"busy\"} %d\njighub_heavy_rejected_total{reason=\"too_big\"} %d\n", m.busy.Load(), m.tooBig.Load()) // idioma: no (métricas)
}

// autoBudget calcula el total a partir de los límites de este proceso.
func autoBudget() int64 { return budget(debug.SetMemoryLimit(-1), Limit()) }

// budget es el total que sale de GOMEMLIMIT (ya es un margen bajo el del sistema) o, sin él, del `memory.max` del cgroup (el
// MemoryMax de systemd).
func budget(goLimit, limit int64) int64 {
	switch {
	case goLimit > 0 && goLimit < math.MaxInt64:
		return goLimit / 10 * 7
	case limit > 0:
		return limit / 100 * 45
	}
	return defaultBudget
}

// cgroupLimit es el `memory.max` más bajo entre el cgroup del proceso y sus padres (cgroup v2); 0 si no hay ninguno.
func cgroupLimit(self, root string) int64 {
	b, err := os.ReadFile(self)
	if err != nil {
		return 0
	}
	_, path, ok := strings.Cut(string(b), "0::")
	if !ok {
		return 0
	}
	path, _, _ = strings.Cut(path, "\n")
	var limit int64
	for {
		if v, err := os.ReadFile(root + strings.TrimSuffix(path, "/") + "/memory.max"); err == nil {
			if n, err := strconv.ParseInt(strings.TrimSpace(string(v)), 10, 64); err == nil && n > 0 && (limit == 0 || n < limit) {
				limit = n
			}
		}
		i := strings.LastIndex(path, "/")
		if path == "" || path == "/" || i < 0 {
			return limit
		}
		path = path[:i]
	}
}
