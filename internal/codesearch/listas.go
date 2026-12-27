package codesearch

// Las listas de archivos pesan según el proyecto (cientos de megas en uno enorme), así que todo lo que se hace con ellas tiene
// tope en bytes: lo que queda guardado entre peticiones (las de uso más reciente, tope.Caches.Lists), lo que puede pesar una sola
// y lo que suman las que se están leyendo o usando sin haberse guardado, que sale de la memoria de los trabajos pesados. No es una
// cuenta exacta: una lista guardada que se echa mientras alguien aún la usa deja de contar aunque siga en memoria hasta que la suelte.

import (
	"container/list"
	"context"
	"errors"
	"sync"
	"unsafe"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// ErrListTooBig dice que la lista de archivos de un proyecto no cabe: ni se lee entera ni se puede buscar en él.
var ErrListTooBig = idioma.NuevoError(textos.CodigoBuscaListTooBig)

// ErrListBusy dice que ahora mismo se están leyendo demasiadas listas grandes.
var ErrListBusy = idioma.NuevoError(textos.CodigoBuscaListBusy)

const (
	// minList es lo que puede pesar una lista aunque lo guardado sea menos. Cabe en lo que aparta una búsqueda (MemoryPerSearch).
	minList = 32 << 20
	// freeList es lo que una lista puede pesar sin pedir memoria aparte (va dentro de lo que ya apartó quien busca o indexa), y
	// loanStep, de cuánto en cuánto se pide lo demás.
	freeList = 4 << 20
	loanStep = 4 << 20
	// minFileCost es lo menos que pesa un archivo en la lista (la ficha, la huella y una ruta corta).
	minFileCost = 128
	// markerCost es lo que se cuenta por cada entrada, y todo lo que se cuenta por recordar que un @N no cabe.
	markerCost = 512
)

// listKey distingue la fila del proyecto en jighub (uno recreado con el mismo nombre es otra) además del nombre y el tronco.
type listKey struct {
	jd    TreeReader
	owner uuid.UUID
	scope string
	tx    uint64
}

type listEntry struct {
	key     listKey
	project string
	snap    *Snapshot // nil: este @N no cabe
	size    int64
}

// loan es lo que una lista tiene tomado de la memoria de los trabajos pesados mientras se lee y mientras alguien la usa.
type loan struct {
	size  int64
	given []func()
}

// cover pide lo que falte para una lista de n bytes, sin esperar: ok es false si no hay sitio.
func (l *loan) cover(memory *tope.Memory, n int64) bool {
	for l.size < n-freeList {
		release, ok := memory.TryLend(loanStep)
		if !ok {
			return false
		}
		l.size += loanStep
		l.given = append(l.given, release)
	}
	return true
}

// repay devuelve todo lo tomado.
func (l *loan) repay() {
	for _, release := range l.given {
		release()
	}
	l.size, l.given = 0, nil
}

// reading es una lectura en curso, que comparten quienes piden lo mismo a la vez.
type reading struct {
	done      chan struct{}
	snap      *Snapshot
	err       error
	abandoned bool // quien la empezó se fue
	users     int  // quienes la esperan o la usan; con lists tomado
	loan      loan
}

// leave es de quien deja de esperar o de usar la lista: el último devuelve lo tomado.
func (f *reading) leave() {
	lists.Lock()
	defer lists.Unlock()
	if f.users--; f.users == 0 {
		f.loan.repay()
	}
}

type flightKey struct {
	listKey
	epoch uint64
}

var lists = struct {
	sync.Mutex
	m      map[listKey]*list.Element
	order  *list.List // la de uso más reciente delante
	used   int64
	cache  int64
	one    int64
	memory *tope.Memory // de donde se toma lo que se lee o se usa sin estar guardado
	// epoch sube al olvidar un proyecto: una lectura que empezó antes no se guarda ni admite que se le unan.
	epoch   uint64
	flights map[flightKey]*reading
}{m: map[listKey]*list.Element{}, order: list.New(), cache: tope.OwnCaches.Lists, one: oneList(), memory: tope.Heavy, flights: map[flightKey]*reading{}}

// oneList es lo más que puede pesar una lista: su memoria entera o, si es menos, lo que aparta una búsqueda.
func oneList() int64 { return max(tope.OwnCaches.Lists, minList) }

func setListLimits(cache, one int64) {
	lists.Lock()
	defer lists.Unlock()
	lists.cache, lists.one = cache, one
	evict(0)
}

// evict hace sitio para n bytes; con lists tomado.
func evict(n int64) {
	for lists.used+n > lists.cache && lists.order.Len() > 0 {
		drop(lists.order.Back())
	}
}

// drop quita una entrada; con lists tomado.
func drop(e *list.Element) {
	le := lists.order.Remove(e).(*listEntry)
	delete(lists.m, le.key)
	lists.used -= le.size
}

// keep guarda lo leído si cabe y dice si lo guardó; con lists tomado.
func keep(key listKey, project string, snap *Snapshot) bool {
	size := int64(markerCost)
	if snap != nil {
		size += snap.bytes() // con lo de la entrada: ni una lista vacía es gratis
	}
	if e := lists.m[key]; e != nil {
		drop(e)
	}
	if size > lists.cache {
		return false
	}
	evict(size)
	lists.m[key] = lists.order.PushFront(&listEntry{key: key, project: project, snap: snap, size: size})
	lists.used += size
	return true
}

// Forget olvida las listas de un proyecto de jig (todos sus troncos). Se llama al borrarlo.
func Forget(project string) {
	lists.Lock()
	defer lists.Unlock()
	lists.epoch++
	for e := lists.order.Front(); e != nil; {
		next := e.Next()
		if e.Value.(*listEntry).project == project {
			drop(e)
		}
		e = next
	}
}

// Room dice si la lista de un proyecto de files archivos cabe sin echar otra: para no leer al arrancar lo que no se va a guardar.
func Room(files int) bool {
	lists.Lock()
	defer lists.Unlock()
	return lists.used+int64(files)*minFileCost <= lists.cache
}

// Read es walk partiendo de la última lista guardada de ese tronco (scope distingue proyecto y tronco; owner es la fila del
// proyecto). Lo leído se guarda mientras quepa; lo que no cabe se devuelve igual y no se guarda. Sin error, quien llama llama a
// release cuando deja de usar la lista: hasta entonces una lista que no se llegó a guardar sigue contando.
func Read(ctx context.Context, jd TreeReader, owner uuid.UUID, scope, project string, tx uint64) (snap *Snapshot, release func(), err error) {
	key := listKey{jd, owner, scope, tx}
	for retried := false; ; {
		lists.Lock()
		if e := lists.m[key]; e != nil {
			lists.order.MoveToFront(e)
			snap := e.Value.(*listEntry).snap
			lists.Unlock()
			if snap == nil {
				return nil, nil, ErrListTooBig
			}
			return snap, func() {}, nil
		}
		fk := flightKey{key, lists.epoch}
		if f := lists.flights[fk]; f != nil {
			f.users++
			lists.Unlock()
			select {
			case <-f.done:
			case <-ctx.Done():
				f.leave()
				return nil, nil, ctx.Err()
			}
			if f.err == nil {
				return f.snap, sync.OnceFunc(f.leave), nil
			}
			f.leave()
			// El fallo de quien leyó puede ser solo suyo (se fue, su permiso, un corte): se intenta por cuenta propia una vez.
			if errors.Is(f.err, ErrListTooBig) || retried && !f.abandoned {
				return nil, nil, f.err
			}
			retried = retried || !f.abandoned
			continue
		}
		var prev *Snapshot
		for k, e := range lists.m {
			if k.jd == jd && k.owner == owner && k.scope == scope && k.tx < tx && (prev == nil || k.tx > prev.Tx) {
				if s := e.Value.(*listEntry).snap; s != nil {
					prev = s
				}
			}
		}
		f := &reading{done: make(chan struct{}), err: errors.New("la lectura de la lista no terminó"), users: 1} // idioma: no
		lists.flights[fk] = f
		memory := lists.memory
		lists.Unlock()
		func() {
			defer func() {
				f.abandoned = f.err != nil && ctx.Err() != nil
				lists.Lock()
				defer lists.Unlock()
				delete(lists.flights, fk)
				if lists.epoch == fk.epoch {
					switch {
					case f.err == nil:
						if keep(key, project, f.snap) {
							f.loan.repay() // lo guardado ya está contado en Caches.Lists
						}
					case errors.Is(f.err, ErrListTooBig):
						keep(key, project, nil)
					}
				}
				if f.err != nil { // no hay lista que usar: lo tomado se devuelve ya, aunque otros la esperaran
					f.users--
					f.loan.repay()
				}
				close(f.done)
			}()
			f.snap, f.err = walk(ctx, jd, project, tx, prev, memory, &f.loan)
		}()
		if f.err != nil {
			return nil, nil, f.err
		}
		return f.snap, sync.OnceFunc(f.leave), nil
	}
}

// Walk lee el árbol de @tx sin guardarlo ni compartirlo (con los mismos topes que Read); lo que tome lo devuelve al terminar.
func Walk(ctx context.Context, jd TreeReader, project string, tx uint64, prev *Snapshot) (*Snapshot, error) {
	lists.Lock()
	memory := lists.memory
	lists.Unlock()
	var borrowed loan
	defer borrowed.repay()
	return walk(ctx, jd, project, tx, prev, memory, &borrowed)
}

// listLimit es lo más que puede pesar una lista leída con memory: nunca más de lo que se puede llegar a tomar de ella con una
// búsqueda ya apartada, o en vez de «no cabe» se contestaría «ocupado» siempre.
// ListLimit es lo más que puede pesar la lista de un proyecto con el reparto memory: lo que puede llegar a tener tomado de él
// quien la usa.
func ListLimit(memory *tope.Memory) int64 { return listLimit(memory) }

func listLimit(memory *tope.Memory) int64 {
	lists.Lock()
	one := lists.one
	lists.Unlock()
	lendable := max(memory.Max()-MemoryPerSearch, 0)
	return min(one, freeList+lendable/loanStep*loanStep)
}

// fileCost son los bytes que retiene un archivo de la lista. Las cadenas se redondean por encima, como las reparte el asignador.
func fileCost(f File) int64 {
	return int64(unsafe.Sizeof(f)) + textCost(f.Path) + textCost(f.Hash)
}

func textCost(s string) int64 {
	if s == "" {
		return 0
	}
	n := int64(len(s))
	return (n + n/8 + 15) &^ 15
}

// bytes es lo que retiene la lista entera, con el hueco que sobre en el arreglo.
func (s *Snapshot) bytes() int64 {
	n := int64(cap(s.Files)-len(s.Files)) * int64(unsafe.Sizeof(File{}))
	if s.noise > 0 { // la segunda lista, sin ruido: sus textos son los de la primera
		n += int64(cap(s.clean)) * int64(unsafe.Sizeof(File{}))
	}
	for _, f := range s.Files {
		n += fileCost(f)
	}
	n += int64(len(s.lower)) + 4*int64(len(s.starts))
	return n
}
