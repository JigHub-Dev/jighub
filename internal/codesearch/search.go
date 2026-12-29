package codesearch

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Topes de una búsqueda.
const (
	// maxSearchTime es el plazo de una petición.
	maxSearchTime = 10 * time.Second
	// Cada persona (o dirección, sin sesión) gasta como mucho budgetTime de búsqueda cada budgetWindow.
	budgetWindow = time.Minute
	budgetTime   = 30 * time.Second
)

// ErrQuota dice que quien busca ya gastó su tiempo de búsqueda de este rato.
var ErrQuota = idioma.NuevoError(textos.CodigoBuscaQuota)

type spending struct {
	from time.Time
	used time.Duration
}

var spent = struct {
	sync.Mutex
	m map[uuid.UUID]spending
}{m: map[uuid.UUID]spending{}}

// overTime es ErrQuota diciendo cuánto cabe y cuándo vuelve a caber.
type overTime struct{ retry time.Duration }

func (e overTime) Error() string {
	return fmt.Sprintf("has gastado mucho tiempo de búsqueda: caben %s %s; espera %s", tope.Wait(budgetTime), tope.Every(budgetWindow), tope.Wait(e.retry)) // idioma: no
}
func (e overTime) Unwrap() error          { return ErrQuota }
func (e overTime) RetryIn() time.Duration { return e.retry }

// Budget es cuánto tiempo de búsqueda cabe a cada persona y en qué ventana.
func Budget() (most, window time.Duration) { return budgetTime, budgetWindow }

// QuotaHint dice cuánto tiempo de búsqueda cabe y, según err, cuánto falta para volver a buscar.
func QuotaHint(err error) string {
	return fmt.Sprintf("Cada persona puede gastar %s de búsqueda %s. Vuelve a intentarlo dentro de %s.", tope.Wait(budgetTime), tope.Every(budgetWindow), tope.Wait(tope.RetryIn(err))) // idioma: no
}

// QuotaHintFor es QuotaHint en el idioma de ctx, para la web.
func QuotaHintFor(ctx context.Context, err error) string {
	return textos.CodigoBuscaQuotaHint.T(ctx, tope.Wait(budgetTime), tope.Wait(tope.RetryIn(err)))
}

// budgetWait es cuánto le falta a who para poder volver a buscar; 0 si aún le cabe.
func budgetWait(who uuid.UUID, now time.Time) time.Duration {
	spent.Lock()
	defer spent.Unlock()
	s := spent.m[who]
	if now.Sub(s.from) >= budgetWindow || s.used < budgetTime {
		return 0
	}
	return s.from.Add(budgetWindow).Sub(now)
}

// overBudget dice si who ya gastó lo suyo en este rato.
func overBudget(who uuid.UUID, now time.Time) bool { return budgetWait(who, now) > 0 }

// charge apunta a who el tiempo que duró una búsqueda.
func charge(who uuid.UUID, from, to time.Time) {
	spent.Lock()
	defer spent.Unlock()
	if len(spent.m) > 10_000 {
		for k, s := range spent.m {
			if to.Sub(s.from) >= budgetWindow {
				delete(spent.m, k)
			}
		}
	}
	s := spent.m[who]
	if to.Sub(s.from) >= budgetWindow {
		s = spending{from: from}
	}
	s.used += to.Sub(from)
	spent.m[who] = s
}

// ErrBusy dice que no quedó hueco para buscar.
var ErrBusy = idioma.NuevoError(textos.CodigoBuscaBusy)

// Memoria de la búsqueda. Cada una aparta MemoryPerSearch del reparto de los trabajos pesados (tope.Heavy; lo hace la web antes de
// leer nada) y no corren más de las que caben en MemoryAll ni en lo más que el reparto da a las peticiones (tope.Heavy.Max).
// MemoryPerSearch cubre de sobra lo que una petición guarda: la lista de archivos y una página del buscador cada vez.
const (
	MemoryPerSearch = 40 << 20
	MemoryAll       = 128 << 20
)

// slotsFor es cuántas búsquedas corren a la vez cuando el reparto da room a las peticiones; nunca menos de una.
func slotsFor(room int64) int {
	return max(1, min(tope.Half(), int(min(MemoryAll, room)/MemoryPerSearch)))
}

// searchSlots limita las búsquedas a la vez en la instalación; cada persona, una. Se arma en el primer uso (slots), con el reparto
// ya configurado al arrancar.
var (
	slotsMu     sync.Mutex
	searchSlots *tope.Pool
)

func slots() *tope.Pool {
	slotsMu.Lock()
	defer slotsMu.Unlock()
	if searchSlots == nil {
		searchSlots = tope.New(slotsFor(tope.Heavy.Max()), 1, 10*time.Second)
	}
	return searchSlots
}

// Request es una búsqueda sobre una lista de archivos ya filtrada por ruta, lenguaje y agente.
type Request struct {
	Files      []File // en el orden en que se quieren los resultados
	Matcher    *Matcher
	Context    int // líneas de contexto a cada lado (2)
	MaxMatches int // se deja de buscar al llegar a tantas líneas coincidentes (1000)
	// Limit, si no es cero, acorta el plazo de esta llamada: la búsqueda entre proyectos reparte el suyo (global.go).
	Limit time.Duration
	// Has y HasNot son los contiene: y -contiene: de la consulta (Filters).
	Has, HasNot []string
	Engine      Engine
}

// FileResult es un archivo con coincidencias.
type FileResult struct {
	File
	Found *Found
}

// Result es lo hallado.
type Result struct {
	Files      []FileResult
	Lines      int  // líneas coincidentes en total (cuando Cut, al menos tantas)
	Cut        bool // se dejó de buscar al llegar al tope
	Slow       bool // se cortó por plazo: otra vez, con el servidor más libre, puede dar más
	Considered int  // archivos entre los que se buscó
	Elapsed    time.Duration
}

// DefaultMaxMatches es el tope de líneas coincidentes por búsqueda.
const DefaultMaxMatches = 1000

// Esperan hueco como mucho maxWaiting peticiones en toda la instalación y waitingEach por persona; las demás reciben
// ErrBusy al momento.
var maxWaiting = 2 * tope.Half()

const waitingEach = 1

var waiting = struct {
	sync.Mutex
	n  int
	by map[uuid.UUID]int
}{by: map[uuid.UUID]int{}}

// enqueue apunta a who en la cola de espera si cabe.
func enqueue(who uuid.UUID, known bool) bool {
	waiting.Lock()
	defer waiting.Unlock()
	if waiting.n >= maxWaiting || (known && waiting.by[who] >= waitingEach) {
		return false
	}
	waiting.n++
	if known {
		waiting.by[who]++
	}
	return true
}

func dequeue(who uuid.UUID, known bool) {
	waiting.Lock()
	defer waiting.Unlock()
	waiting.n--
	if known {
		if waiting.by[who]--; waiting.by[who] <= 0 {
			delete(waiting.by, who)
		}
	}
}

// slot toma un hueco de búsqueda, esperando solo si hay sitio en la cola. La cuota se mira antes y otra vez tras esperar.
func slot(ctx context.Context) (release func(), err error) {
	who, known, _ := tope.Who(ctx)
	if d := budgetWait(who, time.Now()); known && d > 0 {
		return nil, overTime{d}
	}
	all := slots()
	release, ok := all.TryAcquire(ctx)
	if ok {
		return release, nil
	}
	if enqueue(who, known) {
		release, ok = all.Acquire(ctx)
		dequeue(who, known)
	}
	if !ok {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, ErrBusy
	}
	if d := budgetWait(who, time.Now()); known && d > 0 {
		release()
		return nil, overTime{d}
	}
	return release, nil
}

type heldKey struct{}

// held es el hueco que una petición tomó con Enter, o por qué no lo consiguió.
type held struct {
	release func()
	left    atomic.Bool
	err     error
	worked  atomic.Int64 // lo que esta petición lleva trabajando con hueco: filtrar y buscar comparten un plazo
	visitor bool         // sin sesión: su plazo es VisitorSearchTime
}

// timeLeft es lo que queda del plazo de la búsqueda de esta petición.
func timeLeft(ctx context.Context) time.Duration {
	if h, ok := ctx.Value(heldKey{}).(*held); ok {
		limit := maxSearchTime
		if h.visitor {
			limit = VisitorSearchTime
		}
		return limit - time.Duration(h.worked.Load())
	}
	return maxSearchTime
}

// Enter toma el hueco de búsqueda de una petición antes de que aparte memoria, para no esperar con ella apartada: Select y
// Search con el contexto devuelto no piden otro. Si no lo consigue, Refused dice por qué y esas llamadas fallan con lo mismo.
// Quien llama a Enter llama siempre a Leave.
func Enter(ctx context.Context) context.Context {
	release, err := slot(ctx)
	return context.WithValue(ctx, heldKey{}, &held{release: release, err: err})
}

// Refused es la negativa que recibió Enter; nil si hay hueco o no se llamó.
func Refused(ctx context.Context) error {
	if h, ok := ctx.Value(heldKey{}).(*held); ok {
		return h.err
	}
	return nil
}

// Leave suelta el hueco de Enter. Se puede llamar más de una vez, y sin Enter no hace nada.
func Leave(ctx context.Context) {
	if h, ok := ctx.Value(heldKey{}).(*held); ok && h.err == nil {
		h.left.Store(true)
		h.release()
	}
}

// turn toma un hueco de búsqueda para quien pide (o usa el de Enter) y le apunta, al soltarlo, el tiempo que trabajó con él.
func turn(ctx context.Context) (done func(), err error) {
	who, known, _ := tope.Who(ctx)
	release := func() {}
	if h, ok := ctx.Value(heldKey{}).(*held); ok && !h.left.Load() {
		if h.err != nil {
			return nil, h.err
		}
		if d := budgetWait(who, time.Now()); known && d > 0 {
			return nil, overTime{d}
		}
	} else if release, err = slot(ctx); err != nil {
		return nil, err
	}
	from := time.Now()
	return func() {
		if h, ok := ctx.Value(heldKey{}).(*held); ok {
			h.worked.Add(int64(time.Since(from)))
		}
		// Primero la cuota: quien espera el hueco la vuelve a mirar en cuanto se suelta.
		if known {
			charge(who, from, time.Now())
		}
		release()
	}, nil
}

// Search busca en los archivos de req. Un fallo del buscador es ErrSearch o ErrBusy: nunca un resultado vacío.
func Search(ctx context.Context, req Request) (Result, error) {
	if err := Check(req.Matcher, req.Context, Filters{Has: req.Has, HasNot: req.HasNot}); err != nil {
		return Result{}, err
	}
	done, err := turn(ctx)
	if err != nil {
		return Result{}, err
	}
	defer done()
	start := time.Now()
	limit := timeLeft(ctx)
	if req.Limit > 0 {
		limit = min(limit, req.Limit)
	}
	maxMatches := req.MaxMatches
	if maxMatches <= 0 {
		maxMatches = DefaultMaxMatches
	}
	res, err := collect(ctx, req, maxMatches, start.Add(limit))
	if err != nil && ctx.Err() != nil {
		err = ctx.Err()
	}
	res.Elapsed = time.Since(start)
	return res, err
}
