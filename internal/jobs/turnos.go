package jobs

import (
	"math/rand/v2"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Las entregas de webhooks tienen su propia cola, así el correo y los avisos de seguridad nunca esperan detrás de ellas.
// Dentro, cada dueño de organizaciones, cada organización y cada webhook tienen un tope de entregas a la vez: un destino lento no deja sin turno a los
// demás. La que no tiene turno se aplaza (river.JobSnooze no gasta un intento). Los topes son por proceso.
const (
	// QueueWebhooks es la cola de las entregas.
	QueueWebhooks = "webhooks"

	webhookWorkers  = 16 // entregas a la vez en total
	webhookPerOwner = 6  // entre todas las organizaciones que creó una persona
	webhookPerOrg   = 3
	webhookPerHook  = 2
	webhookPerHost  = 6 // al mismo destino, sean de quien sean
	// webhookSlowMax es cuántos de los puestos pueden estar a la vez con destinos o dueños que vienen tardando más de
	// webhookSlow: el resto queda para quien contesta enseguida.
	webhookSlowMax = 8
	webhookSlow    = 3 * time.Second
	// webhookInDefault es cuántas entregas encoladas antes de existir la cola propia corren a la vez en la cola por defecto:
	// le dejan sitio al correo mientras se vacían.
	webhookInDefault = 2

	turnGuess    = 600 * time.Millisecond // lo que se supone que tarda una entrega mientras no se haya medido
	turnMinStep  = 200 * time.Millisecond
	turnMaxDelay = 5 * time.Minute
)

// turns reparte los turnos de entrega.
type turns struct {
	mu        sync.Mutex
	owners    map[uuid.UUID]*ownerTurns
	orgs      map[uuid.UUID]int
	hooks     map[uuid.UUID]int
	inDefault int

	// Destinos y ritmo de quien tarda, con su propio candado (se toma antes que mu, nunca al revés).
	hostMu     sync.Mutex
	hosts      map[string]*pace
	slowOwners map[uuid.UUID]*pace
	slow       int // entregas en curso de quien venía tardando
}

// pace es lo que se sabe de un destino (o de un dueño): cuántas tiene en curso, lo que tardan y cuántas van este minuto.
type pace struct {
	running, n  int
	took        time.Duration
	since, last time.Time
}

type ownerTurns struct {
	running int
	took    time.Duration // lo que vienen tardando sus entregas
	next    time.Time     // hasta cuándo hay turnos repartidos a las aplazadas
}

func newTurns() *turns {
	return &turns{owners: map[uuid.UUID]*ownerTurns{}, orgs: map[uuid.UUID]int{}, hooks: map[uuid.UUID]int{},
		hosts: map[string]*pace{}, slowOwners: map[uuid.UUID]*pace{}}
}

func paceOf[K comparable](m map[K]*pace, k K, now time.Time) *pace {
	if len(m) > 2000 { // no crece sin fin
		for k, p := range m {
			if p.running == 0 && now.Sub(p.last) > time.Minute {
				delete(m, k)
			}
		}
	}
	p := m[k]
	if p == nil {
		p = &pace{}
		m[k] = p
	}
	if p.running == 0 && now.Sub(p.last) > 10*time.Minute { // lo medido hace rato ya no dice nada
		p.took = 0
	}
	return p
}

// takeFor es take mirando además el destino: su tope a la vez, su ritmo por minuto (perMinute; 0, sin tope) y que quien
// tarda no ocupe todos los puestos.
func (t *turns) takeFor(owner, org, hook uuid.UUID, inDefault bool, host string, perMinute int) (release func(), wait time.Duration) {
	t.hostMu.Lock()
	defer t.hostMu.Unlock()
	now := time.Now()
	h, o := paceOf(t.hosts, host, now), paceOf(t.slowOwners, owner, now)
	if now.Sub(h.since) >= time.Minute {
		h.since, h.n = now, 0
	}
	slow := h.took > webhookSlow || o.took > webhookSlow
	switch {
	case perMinute > 0 && h.n >= perMinute:
		return nil, h.since.Add(time.Minute).Sub(now) + rand.N(10*time.Second)
	case h.running >= webhookPerHost, slow && t.slow >= webhookSlowMax:
		return nil, time.Second + rand.N(4*time.Second)
	}
	done, wait := t.take(owner, org, hook, inDefault)
	if done == nil {
		return nil, wait
	}
	h.running, h.n, h.last = h.running+1, h.n+1, now
	o.running, o.last = o.running+1, now
	if slow {
		t.slow++
	}
	return func() {
		done()
		t.hostMu.Lock()
		defer t.hostMu.Unlock()
		took := time.Since(now)
		for _, p := range []*pace{h, o} {
			p.running--
			p.last = time.Now()
			if p.took == 0 {
				p.took = took
			} else {
				p.took = (p.took + took) / 2
			}
		}
		if slow {
			t.slow--
		}
	}, 0
}

// take da un turno y devuelve cómo soltarlo; sin turno, release es nil y wait dice cuánto aplazar. Las aplazadas de un
// dueño se escalonan al ritmo al que se le liberan turnos: así una cola larga no vuelve entera cada pocos segundos y
// conserva más o menos su orden.
func (t *turns) take(owner, org, hook uuid.UUID, inDefault bool) (release func(), wait time.Duration) {
	t.mu.Lock()
	defer t.mu.Unlock()
	o := t.owners[owner]
	if o == nil {
		o = &ownerTurns{took: turnGuess}
		t.owners[owner] = o
	}
	limit := 0
	switch {
	case t.hooks[hook] >= webhookPerHook:
		limit = webhookPerHook
	case t.orgs[org] >= webhookPerOrg:
		limit = webhookPerOrg
	case o.running >= webhookPerOwner:
		limit = webhookPerOwner
	case inDefault && t.inDefault >= webhookInDefault:
		limit = webhookInDefault
	}
	if limit > 0 {
		now := time.Now()
		if o.next.Before(now) {
			o.next = now
		}
		o.next = o.next.Add(max(o.took/time.Duration(limit), turnMinStep))
		if o.next.After(now.Add(turnMaxDelay)) { // las que no caben se reparten, para que no vuelvan todas juntas
			o.next = now.Add(turnMaxDelay)
			return nil, turnMaxDelay/2 + rand.N(turnMaxDelay/2)
		}
		return nil, o.next.Sub(now)
	}
	o.running++
	t.orgs[org]++
	t.hooks[hook]++
	if inDefault {
		t.inDefault++
	}
	start := time.Now()
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		o.running--
		o.took = (o.took + time.Since(start)) / 2
		if t.orgs[org]--; t.orgs[org] == 0 {
			delete(t.orgs, org)
		}
		if t.hooks[hook]--; t.hooks[hook] == 0 {
			delete(t.hooks, hook)
		}
		if inDefault {
			t.inDefault--
		}
		if o.running == 0 && !o.next.After(time.Now()) {
			delete(t.owners, owner)
		}
	}, 0
}
