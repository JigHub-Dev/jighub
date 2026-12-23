package tope

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Allowance es cuánto rato puede ocupar cada visitante sin sesión algo caro en cada ventana: los huecos de un Pool dicen
// cuántos a la vez y esto, que uno no encadene uno tras otro sin fin. Cuenta por la misma identidad que los huecos (Who); quien
// tiene cuenta y el propio servidor no cuentan.
type Allowance struct {
	max, window time.Duration
	now         func() time.Time

	mu sync.Mutex
	by map[uuid.UUID]charged
}

type charged struct {
	since time.Time // empieza su ventana
	spent time.Duration
}

const maxCharged = 50000 // las claves salen de la dirección de quien llama: sin tope las pondría él

// NewAllowance deja a cada visitante max en cada window; now es el reloj.
func NewAllowance(max, window time.Duration, now func() time.Time) *Allowance {
	return &Allowance{max: max, window: window, now: now, by: map[uuid.UUID]charged{}}
}

// allowanceKey es a quién se le cuenta; ok es false si no hay a quién (cuenta, servidor o visita sin dirección).
func allowanceKey(ctx context.Context) (uuid.UUID, bool) {
	who, _, anon := Who(ctx)
	return who, anon && who != uuid.Nil
}

// Spent dice si quien pide ya gastó lo de esta ventana. La última vez que empieza puede pasarse.
func (a *Allowance) Spent(ctx context.Context) bool {
	who, ok := allowanceKey(ctx)
	if !ok {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	c, found := a.by[who]
	return found && a.now().Sub(c.since) < a.window && c.spent >= a.max
}

// Charge apunta d a quien pide.
func (a *Allowance) Charge(ctx context.Context, d time.Duration) {
	who, ok := allowanceKey(ctx)
	if !ok {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	c, found := a.by[who]
	if !found || now.Sub(c.since) >= a.window {
		if !found && len(a.by) >= maxCharged {
			for k, v := range a.by {
				if now.Sub(v.since) >= a.window {
					delete(a.by, k)
				}
			}
			if len(a.by) > maxCharged/2 {
				a.by = map[uuid.UUID]charged{}
			}
		}
		c = charged{since: now}
	}
	c.spent += d
	a.by[who] = c
}
