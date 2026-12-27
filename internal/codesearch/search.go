package codesearch

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/obs"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Topes de una búsqueda: el motor es RE2 (lineal), pero un patrón grande sobre todo un árbol sigue costando minutos de núcleo.
const (
	// maxSearchTime es el plazo de una petición; se mira antes de cada línea.
	maxSearchTime = 10 * time.Second
	// maxSearchWork es el trabajo de una petición, en bytes mirados por instrucciones del programa.
	maxSearchWork = 4_000_000_000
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
// MemoryPerSearch es lo peor medido redondeado hacia arriba: con archivos de 1 MiB, lo vivo no pasa de 16 MB por búsqueda y lo que el
// proceso toma de más llega a 38 MB por búsqueda con tres a la vez (azar_ataque_test.go, TestAzarVivo).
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
	Project    uuid.UUID
	Files      []File // en el orden en que se quieren los resultados
	Matcher    *Matcher
	Context    int // líneas de contexto a cada lado (2)
	MaxMatches int // se deja de buscar al llegar a tantas líneas coincidentes (1000)
	// Limit, si no es cero, acorta el plazo de esta llamada: la búsqueda entre proyectos reparte el suyo (global.go).
	Limit time.Duration
	// Has y HasNot son los contiene: y -contiene: de la consulta (Filters).
	Has, HasNot []string
	// Second permite contestar o comparar con el segundo motor (segundo.go); nil, solo PostgreSQL.
	Second *Second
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
	Slow       bool // se cortó por plazo o por trabajo: otra vez, con el servidor más libre, puede dar más
	Considered int  // archivos entre los que se buscó
	Candidates int  // los que pasaron la preselección del índice
	Broken     int  // archivos en los que buscar falló: el resultado está incompleto y no se guarda
	Unindexed  int  // archivos cuyo texto no está en el índice (tope del proyecto o limpieza): no se buscó en ellos
	Elapsed    time.Duration
}

// DefaultMaxMatches es el tope de líneas coincidentes por búsqueda.
const DefaultMaxMatches = 1000

// Una tanda es lo que se trae y se tiene en memoria a la vez: hasta batchFiles archivos y batchBytes de contenido (un archivo
// indexado nunca pasa de MaxIndexBytes). Así los archivos grandes van de uno en uno, en un solo hilo.
const (
	batchFiles = 64
	batchBytes = MaxIndexBytes
)

// filesChunk es cuántos archivos se preseleccionan a la vez: sus huellas, mapas y consultas pasan de 100 MB con un árbol de
// 190 000 archivos preparado de una vez, mucho más que MemoryPerSearch.
const filesChunk = 8192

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
	work    atomic.Int64 // trabajo del motor, de todas las llamadas de la petición (maxSearchWork)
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

// Search busca en los archivos que el índice sabe. Los omitidos no aparecen (Progress los cuenta) y los que no están en el índice
// se cuentan en Result.Unindexed.
func Search(ctx context.Context, db DB, req Request) (Result, error) {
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
	mode := secondMode.Load()
	if mode == secondAnswers && req.expressible() {
		// La mitad del plazo como mucho: si no contesta, a PostgreSQL le queda la otra.
		if res, ok := answer(ctx, req, maxMatches, min(limit/2, engineWait)); ok {
			res.Elapsed = time.Since(start)
			return res, nil
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		limit -= time.Since(start)
	}
	var searchable map[string]bool // solo al comparar
	if mode == secondCompare && req.Second != nil {
		searchable = map[string]bool{}
	}
	res, err := searchIndex(ctx, db, req, maxMatches, time.Now().Add(limit), searchable)
	res.Elapsed = time.Since(start)
	if err == nil && searchable != nil {
		compare(req, res, searchable)
	}
	return res, err
}

// searchIndex es la búsqueda en PostgreSQL y RE2. Con searchable apunta las huellas cuyo texto está en el índice.
func searchIndex(ctx context.Context, db DB, req Request, maxMatches int, deadline time.Time, searchable map[string]bool) (Result, error) {
	work := new(atomic.Int64)
	if h, ok := ctx.Value(heldKey{}).(*held); ok {
		work = &h.work
	}
	over := func() bool { return ctx.Err() != nil || work.Load() > maxSearchWork || time.Now().After(deadline) }
	cost := int64(max(req.Matcher.cost, 1))
	stop := func(scanned int) bool {
		work.Add(int64(scanned) * cost)
		return over()
	}
	// Una expresión regular usa un solo núcleo por búsqueda: con los huecos, nunca más de la mitad de la máquina.
	workers := 4
	if req.Matcher.Literal == "" {
		workers = 1
	}
	holds := contentFilter(req.Has, req.HasNot)
	res := Result{Considered: len(req.Files)}
	// Lo que se prepara para preseleccionar pesa según cuántos archivos son, así que va por tramos de filesChunk.
	for rest := req.Files; len(rest) > 0 && !res.Cut; {
		if len(rest) < len(req.Files) {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if over() {
				res.Cut, res.Slow = true, true
				break
			}
		}
		part := rest[:min(filesChunk, len(rest))]
		rest = rest[len(part):]
		seen := map[string]bool{}
		var hashes []string
		for _, f := range part {
			if f.Hash != "" && !seen[f.Hash] {
				seen[f.Hash] = true
				hashes = append(hashes, f.Hash)
			}
		}
		// Qué hay en el índice se mira antes y después de la preselección: un archivo que no salió en ella solo se da por mirado si
		// estaba en los dos momentos (entre medias se puede borrar o indexar).
		before, err := indexed(ctx, db, req.Project, hashes)
		if err != nil {
			return res, err
		}
		cands, err := candidates(ctx, db, req.Project, hashes, req.Matcher.Need)
		if err != nil {
			return res, err
		}
		after, err := indexed(ctx, db, req.Project, hashes)
		if err != nil {
			return res, err
		}
		if searchable != nil {
			for h, skip := range after {
				if skip == "" {
					searchable[h] = true
				}
			}
		}
		isCand := make(map[string]bool, len(cands))
		for _, h := range cands {
			isCand[h] = true
		}
		var todo []File
		for _, f := range part {
			if isCand[f.Hash] {
				todo = append(todo, f)
				continue
			}
			_, was := before[f.Hash]
			_, is := after[f.Hash]
			if f.Hash != "" && !(was && is) { // sin huella no se indexa nunca: Progress lo cuenta entre los omitidos
				res.Unindexed++
			}
		}
		res.Candidates += len(todo)
		for len(todo) > 0 && !res.Cut {
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if over() {
				res.Cut, res.Slow = true, true
				break
			}
			n, size := 1, todo[0].Size
			for n < min(batchFiles, len(todo)) && size+todo[n].Size <= batchBytes {
				size += todo[n].Size
				n++
			}
			batch := todo[:n]
			todo = todo[n:]
			var need []string
			dup := map[string]bool{}
			for _, f := range batch {
				if !dup[f.Hash] {
					dup[f.Hash] = true
					need = append(need, f.Hash)
				}
			}
			texts, err := contents(ctx, db, req.Project, need)
			if err != nil {
				return res, err
			}
			found := make([]*Found, len(batch))
			var wg sync.WaitGroup
			sem := make(chan struct{}, workers)
			// Lo ya hallado en la tanda: con el tope cubierto no se abren más archivos, para no retener líneas que se van a tirar.
			var got, broken atomic.Int64
			for i, f := range batch {
				text, ok := texts[f.Hash]
				if !ok { // era candidato y ya no está
					res.Unindexed++
					continue
				}
				sem <- struct{}{}
				if res.Lines+int(got.Load()) >= maxMatches {
					break
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() { <-sem }()
					done := false
					defer func() {
						if !done {
							broken.Add(1)
						}
					}()
					defer obs.Rescue("codesearch.busqueda")
					if !over() {
						if r := find(req.Matcher, text, req.Context, stop); r != nil && holds(text) {
							found[i] = r
							got.Add(int64(r.Matches))
						}
					}
					done = true
				}()
			}
			wg.Wait()
			res.Broken += int(broken.Load())
			if err := ctx.Err(); err != nil {
				return res, err
			}
			if over() {
				res.Cut, res.Slow = true, true // puede que a esta tanda le falten archivos
			}
			for i, f := range batch {
				if found[i] == nil {
					continue
				}
				res.Files = append(res.Files, FileResult{File: f, Found: found[i]})
				res.Lines += found[i].Matches
				if res.Lines >= maxMatches {
					res.Cut = true
					break
				}
			}
		}
	}
	return res, nil
}

// contentFilter dice si el texto de un archivo lleva todo lo de has y nada de not, sin distinguir mayúsculas.
func contentFilter(has, not []string) func(text string) bool {
	lower := func(list []string) []string {
		out := make([]string, len(list))
		for i, s := range list {
			out[i] = strings.ToLower(s)
		}
		return out
	}
	has, not = lower(has), lower(not)
	return func(text string) bool {
		if len(has)+len(not) == 0 {
			return true
		}
		text = strings.ToLower(text)
		for _, s := range has {
			if !strings.Contains(text, s) {
				return false
			}
		}
		return !slices.ContainsFunc(not, func(s string) bool { return strings.Contains(text, s) })
	}
}
