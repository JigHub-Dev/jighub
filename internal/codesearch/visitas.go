package codesearch

// Las visitas sin sesión hacen cola antes del hueco: a la vez corren las que caben en su fondo de memoria, una por dirección (la
// IPv4 o el /64 de una IPv6: tope.OriginKey), y cada dirección deja como mucho otra esperando. El turno se reparte por lo
// gastado (la suma de lo que han durado sus búsquedas): va primero quien menos ha gastado y, a igualdad, quien llegó después.
// Cada búsqueda de visita dura como mucho VisitorSearchTime, bastante menos que lo que se espera: así quien busca de vez en
// cuando llega aunque ocho direcciones pidan sin parar, y ninguna se queda para siempre detrás.

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/tope"
)

// Lo que se ajusta de las visitas (JIGHUB_SEARCH_VISITOR_*, docs/ACTUALIZAR.md). Se pone al arrancar, antes de atender.
var (
	// VisitorSearchTime es lo que puede durar la búsqueda de una visita; pasado, se corta con lo que haya.
	VisitorSearchTime = 2 * time.Second
	// VisitorWait es lo que una visita hace cola, entre su turno, el hueco y la memoria, antes de un 503.
	VisitorWait = 5 * time.Second
	// VisitorQueue son las visitas que pueden esperar turno: todavía no tienen memoria apartada.
	VisitorQueue = 64
)

// SetVisitors pone esos tres valores; ninguna búsqueda de visita dura más que la de una cuenta.
func SetVisitors(search, wait time.Duration, queued int) {
	VisitorSearchTime, VisitorWait, VisitorQueue = min(search, maxSearchTime), wait, queued
}

const (
	// minTurn es lo menos que se carga un turno: una búsqueda instantánea tampoco sale gratis.
	minTurn = 100 * time.Millisecond
	maxUsed = 10_000 // direcciones de las que se recuerda lo gastado
)

// visitorsAtOnce son las que caben en el fondo de memoria de las búsquedas sin sesión, dejando un hueco para las cuentas.
func visitorsAtOnce() int {
	return max(1, min(slotsFor(tope.Heavy.Max())-1, int(tope.Heavy.VisitorSearchRoom()/MemoryPerSearch)))
}

// line es la cola. now es la marca del último turno dado y used, hasta qué marca ha gastado cada dirección.
type line struct {
	mu      sync.Mutex
	running map[uuid.UUID]bool
	queue   []*place // en orden de llegada
	now     time.Duration
	used    map[uuid.UUID]time.Duration
}

type place struct {
	who   uuid.UUID
	from  time.Duration // now al llegar: quien no ha gastado nada no guarda turnos para después
	ready chan struct{}
}

var visitors = &line{running: map[uuid.UUID]bool{}}

// mark es por dónde va p en el reparto. Con l.mu tomado.
func (l *line) mark(p *place) time.Duration { return max(p.from, l.used[p.who]) }

// charged carga a who lo que duró su búsqueda por encima de lo que ya se le cargó al darle el turno. Sin l.mu tomado.
func (l *line) charged(who uuid.UUID, worked time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.used != nil && worked > minTurn {
		l.used[who] += worked - minTurn
	}
}

// wait espera el turno de who mientras ctx aguante, con atOnce en marcha como mucho. done se llama siempre que ok.
func (l *line) wait(ctx context.Context, who uuid.UUID, atOnce int) (done func(), ok bool) {
	l.mu.Lock()
	if len(l.queue) >= VisitorQueue || slices.ContainsFunc(l.queue, func(p *place) bool { return p.who == who }) {
		l.mu.Unlock()
		return nil, false
	}
	mine := &place{who: who, from: l.now, ready: make(chan struct{})}
	l.queue = append(l.queue, mine)
	l.next(atOnce)
	l.mu.Unlock()
	done = sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.leave(who, atOnce)
	})
	select {
	case <-mine.ready:
		return done, true
	case <-ctx.Done():
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	select {
	case <-mine.ready: // le llegó justo al rendirse: lo pasa
		l.leave(who, atOnce)
	default:
		l.queue = slices.DeleteFunc(l.queue, func(p *place) bool { return p == mine })
	}
	return nil, false
}

// leave suelta el turno de who. Con l.mu tomado.
func (l *line) leave(who uuid.UUID, atOnce int) {
	delete(l.running, who)
	l.next(atOnce)
	if len(l.running) == 0 && len(l.queue) == 0 { // sin nadie no hay turno que repartir: se olvida lo gastado
		l.now, l.used = 0, nil
	}
}

// next reparte los turnos libres. Con l.mu tomado.
func (l *line) next(atOnce int) {
	for len(l.running) < atOnce {
		best := -1
		for i, p := range l.queue {
			if !l.running[p.who] && (best < 0 || l.mark(p) <= l.mark(l.queue[best])) {
				best = i
			}
		}
		if best < 0 {
			return
		}
		p := l.queue[best]
		mark := l.mark(p)
		l.now = max(l.now, mark)
		if l.used == nil || len(l.used) >= maxUsed {
			l.forget()
		}
		l.used[p.who] = mark + minTurn
		l.running[p.who] = true
		close(p.ready)
		l.queue = slices.Delete(l.queue, best, best+1)
	}
}

// forget suelta lo que ya no cambia el orden y, si aun así son demasiadas direcciones, todo. Con l.mu tomado.
func (l *line) forget() {
	if l.used == nil {
		l.used = map[uuid.UUID]time.Duration{}
		return
	}
	maps.DeleteFunc(l.used, func(_ uuid.UUID, used time.Duration) bool { return used <= l.now })
	if len(l.used) >= maxUsed {
		clear(l.used)
	}
}

// EnterWithin es Enter para una visita sin sesión: como mucho wait de cola, sumando su turno y el hueco.
func EnterWithin(ctx context.Context, wait time.Duration) context.Context {
	short, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	h := &held{err: ErrBusy, visitor: true}
	who, _, _ := tope.Who(ctx)
	if done, ok := visitors.wait(short, who, visitorsAtOnce()); ok {
		release, err := slot(short)
		switch {
		case err == nil:
			h.err, h.release = nil, sync.OnceFunc(func() {
				release()
				visitors.charged(who, time.Duration(h.worked.Load()))
				done()
			})
		case errors.Is(err, context.DeadlineExceeded):
			done()
		default:
			done()
			h.err = err
		}
	}
	return context.WithValue(ctx, heldKey{}, h)
}
