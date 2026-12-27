package issueimport

// El turno de importar y migrar. Hay un puesto para importar issues y otro para migrar, que las importaciones no pueden quitarle. El
// puesto y la memoria son solo para procesar lo que ha llegado: se sueltan antes de cada espera al origen y se vuelven a pedir
// después, así que un origen lento o sin fin no frena a nadie. Entra quien lleva más tiempo sin puesto (quien nunca lo tuvo,
// primero), no quien llegó antes.

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Memory es lo que se aparta en tope.Heavy mientras se procesa una respuesta: su copia por elementos y los comentarios de un issue.
// Concurrent es cuántas se procesan a la vez en toda la instalación. Lo que cada una retiene mientras espera al origen (una página y
// un hilo de comentarios) no se aparta: lo acotan PageBytes, CommentBytes y cuántas puede haber en marcha.
const (
	Memory     = 32 << 20
	Concurrent = 2
)

// memoryWait es lo que se espera a que haya memoria antes de rendirse.
const memoryWait = 10 * time.Minute

var (
	importing = &gate{}
	migrating = &gate{}
)

type waiter struct {
	who   uuid.UUID
	ready chan struct{}
}

// gate es un puesto con turno por persona.
type gate struct {
	mu     sync.Mutex
	busy   bool
	turns  uint64
	served map[uuid.UUID]uint64 // persona: cuándo tuvo el puesto por última vez
	queue  []*waiter
}

func (g *gate) take(ctx context.Context, who uuid.UUID) error {
	g.mu.Lock()
	if !g.busy {
		g.give(who)
		g.mu.Unlock()
		return nil
	}
	w := &waiter{who: who, ready: make(chan struct{})}
	g.queue = append(g.queue, w)
	g.mu.Unlock()
	select {
	case <-w.ready:
		return nil
	case <-ctx.Done():
		g.mu.Lock()
		defer g.mu.Unlock()
		if i := slices.Index(g.queue, w); i >= 0 {
			g.queue = slices.Delete(g.queue, i, i+1)
		} else {
			g.next() // le tocó a la vez que se rendía: pasa al siguiente
		}
		return ctx.Err()
	}
}

// give apunta el puesto a who; con g.mu tomado.
func (g *gate) give(who uuid.UUID) {
	if g.served == nil || len(g.served) > 10_000 {
		g.served = map[uuid.UUID]uint64{}
	}
	g.turns++
	g.busy, g.served[who] = true, g.turns
}

// next pasa el puesto a quien lleva más sin él, o lo deja libre; con g.mu tomado.
func (g *gate) next() {
	if len(g.queue) == 0 {
		g.busy = false
		return
	}
	best := 0
	for i, w := range g.queue {
		if g.served[w.who] < g.served[g.queue[best].who] {
			best = i
		}
	}
	w := g.queue[best]
	g.queue = slices.Delete(g.queue, best, best+1)
	g.give(w.who)
	close(w.ready)
}

func (g *gate) leave() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next()
}

// lease es el turno de una importación o una migración: tiene puesto y memoria (free != nil) o está esperando al origen.
type lease struct {
	mu   sync.Mutex
	gate *gate
	who  uuid.UUID
	free func()
}

type leaseKey struct{}

func (l *lease) hold(ctx context.Context) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.free != nil {
		return nil
	}
	if err := l.gate.take(ctx, l.who); err != nil {
		return err
	}
	wait, cancel := context.WithTimeout(ctx, memoryWait)
	defer cancel()
	free, err := tope.Heavy.Lend(wait, Memory)
	if err != nil {
		l.gate.leave()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return &busyError{}
	}
	l.free = free
	return nil
}

// busyError es quedarse sin memoria a mitad: para todo como ErrBudget, sin guardar nada a medias.
type busyError struct{}

func (*busyError) Error() string   { return textos.IssuesIImpOcupado.En(idioma.ES) }
func (*busyError) Unwrap() []error { return []error{ErrBudget, &tope.MemoryError{}} }

func (*busyError) Mensaje(ctx context.Context) string { return textos.IssuesIImpOcupado.T(ctx) }

func (l *lease) drop() {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.free != nil {
		l.free()
		l.free = nil
		l.gate.leave()
	}
}

func leaseOf(ctx context.Context) *lease {
	l, _ := ctx.Value(leaseKey{}).(*lease)
	return l
}

// Reserve espera turno para que who importe issues, lo que dure ctx o como mucho wait (0: sin más plazo que el de ctx). Si ctx ya
// tiene turno (una migración que importa issues) no toma nada. release se llama siempre que no haya error.
func Reserve(ctx context.Context, who uuid.UUID, wait time.Duration) (context.Context, func(), error) {
	return reserve(ctx, importing, who, wait)
}

// ReserveMigration es Reserve en el puesto de las migraciones.
func ReserveMigration(ctx context.Context, who uuid.UUID, wait time.Duration) (context.Context, func(), error) {
	return reserve(ctx, migrating, who, wait)
}

func reserve(ctx context.Context, g *gate, who uuid.UUID, wait time.Duration) (context.Context, func(), error) {
	if leaseOf(ctx) != nil {
		return ctx, func() {}, nil
	}
	l := &lease{gate: g, who: who}
	first := ctx
	if wait > 0 {
		var cancel context.CancelFunc
		first, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	if err := l.hold(first); err != nil {
		return ctx, nil, err
	}
	return context.WithValue(ctx, leaseKey{}, l), l.drop, nil
}
