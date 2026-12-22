// Package tope reparte el trabajo pesado que el servidor hace sobre contenido ajeno: cuántas tareas a la vez en toda la
// instalación y cuántas por persona, para que nadie se coma los núcleos pidiendo lo mismo en paralelo.
//
// Cada clase de trabajo tiene su Pool. Quien tiene un hueco no pide otro del mismo Pool: se quedaría esperándose a sí mismo.
package tope

import (
	"context"
	"net/netip"
	"runtime"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
)

// Pool es un número fijo de huecos con un máximo por persona.
type Pool struct {
	total, each int
	wait        time.Duration

	mu    sync.Mutex
	used  int
	anons int  // huecos en manos de gente sin sesión
	first bool // quien tiene cuenta pasa delante (AccountsFirst)
	ahead int  // cuántos con cuenta esperan hueco
	by    map[uuid.UUID]int
	freed chan struct{} // se cierra y se renueva cada vez que alguien suelta un hueco
}

// New arma un Pool de total huecos, hasta each por persona. Quien no encuentra hueco espera como mucho wait.
func New(total, each int, wait time.Duration) *Pool {
	total = max(total, 1)
	return &Pool{total: total, each: max(min(each, total), 1), wait: wait, by: map[uuid.UUID]int{}, freed: make(chan struct{})}
}

// AccountsFirst es New donde quien tiene cuenta (y el propio servidor) pasa delante: mientras alguno espera porque no hay
// hueco, una visita sin sesión no toma ninguno.
func AccountsFirst(total, each int, wait time.Duration) *Pool {
	p := New(total, each, wait)
	p.first = true
	return p
}

// Compare son las comparaciones de texto (diffs y mezclas de tres vías): la mitad de los núcleos, y una persona la mitad de eso.
var Compare = New(Half(), max(Half()/2, 1), 10*time.Second)

// Half es la mitad de los núcleos, al menos 3: así entre los visitantes sin sesión no queda un solo hueco.
func Half() int { return max(runtime.GOMAXPROCS(0)/2, 3) }

type originKey struct{}

// WithOrigin deja en el contexto de dónde viene la petición (la dirección IP): así cada visitante sin sesión cuenta por su lado.
func WithOrigin(ctx context.Context, origin string) context.Context {
	return context.WithValue(ctx, originKey{}, OriginKey(origin))
}

// OriginKey es la clave con la que se cuenta una dirección IP, en todo lo que limita sin cuenta. Una línea de internet recibe un
// /64 entero de IPv6: cuenta como una sola. Una IPv4 escrita como IPv6 (::ffff:…) cuenta como esa IPv4. Lo que no es una
// dirección queda igual.
func OriginKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.String()
		}
	}
	return a.String()
}

type payerKey struct{}

// ChargeTo hace que lo que pida este contexto cuente contra payer y no contra la cuenta que lo pide: lo de un agente va a la
// cuenta de su responsable.
func ChargeTo(ctx context.Context, payer uuid.UUID) context.Context {
	return context.WithValue(ctx, payerKey{}, payer)
}

// Who dice a quién se le cuenta lo que pide este contexto: la cuenta de la sesión o del token (o quien diga ChargeTo) o, sin
// sesión, su dirección (anon).
// known es false en las tareas propias del servidor, que no tienen máximo propio.
func Who(ctx context.Context) (who uuid.UUID, known, anon bool) {
	actor, known := authz.ActorFrom(ctx)
	if !known {
		return uuid.Nil, false, false
	}
	if actor.ID != uuid.Nil {
		if payer, ok := ctx.Value(payerKey{}).(uuid.UUID); ok {
			return payer, true, false
		}
		return actor.ID, true, false
	}
	if origin, _ := ctx.Value(originKey{}).(string); origin != "" {
		return uuid.NewSHA1(uuid.NameSpaceOID, []byte(origin)), true, true
	}
	return uuid.Nil, true, true
}

// Acquire toma un hueco para quien hace la petición (ver Who). Entre todos los visitantes sin sesión dejan al menos un hueco
// libre para quien tiene cuenta. release se llama siempre que ok, y da igual llamarlo dos veces. ok es false si el contexto
// terminó o no se liberó ningún hueco a tiempo.
func (p *Pool) Acquire(ctx context.Context) (release func(), ok bool) {
	who, known, anon := Who(ctx)
	return p.acquire(ctx, who, known, anon)
}

// TryAcquire es Acquire sin esperar: ok es false si ahora mismo no hay hueco.
func (p *Pool) TryAcquire(ctx context.Context) (release func(), ok bool) {
	if ctx.Err() != nil {
		return nil, false
	}
	who, known, anon := Who(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.try(who, known, anon)
}

// try toma un hueco si lo hay; con p.mu tomado.
func (p *Pool) try(who uuid.UUID, known, anon bool) (func(), bool) {
	if p.used >= p.total || (known && p.by[who] >= p.each) || (anon && (p.anons >= max(p.total-1, 1) || p.ahead > 0)) {
		return nil, false
	}
	p.used++
	if anon {
		p.anons++
	}
	if known {
		p.by[who]++
	}
	return sync.OnceFunc(func() { p.release(who, known, anon) }), true
}

func (p *Pool) acquire(ctx context.Context, who uuid.UUID, known, anon bool) (func(), bool) {
	var timeout <-chan time.Time
	ahead := false // esta espera cuenta en p.ahead
	defer func() {
		if ahead {
			p.mu.Lock()
			defer p.mu.Unlock()
			if p.ahead--; p.ahead == 0 {
				p.wake()
			}
		}
	}()
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		p.mu.Lock()
		if release, ok := p.try(who, known, anon); ok {
			p.mu.Unlock()
			return release, true
		}
		if p.first && !anon && !ahead && p.used >= p.total {
			ahead = true
			p.ahead++
		}
		freed := p.freed
		p.mu.Unlock()
		if timeout == nil {
			t := time.NewTimer(p.wait)
			defer t.Stop()
			timeout = t.C
		}
		select {
		case <-freed:
		case <-timeout:
			return nil, false
		case <-ctx.Done():
			return nil, false
		}
	}
}

func (p *Pool) release(who uuid.UUID, known, anon bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.used--
	if anon {
		p.anons--
	}
	if known {
		if p.by[who]--; p.by[who] <= 0 {
			delete(p.by, who)
		}
	}
	p.wake()
}

// wake despierta a quien espera; con p.mu tomado.
func (p *Pool) wake() {
	close(p.freed)
	p.freed = make(chan struct{})
}
