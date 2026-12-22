package twofactor

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// El freno de los códigos de recuperación: MaxAttempts fallos en LockFor, por cuenta y conexión (tope.OriginKey), y se
// espera a que pase la ventana. No se cuenta por cuenta sola: quien tiene el primer factor podría dejar a la persona sin su
// salida fallando cinco códigos cada cinco minutos, y 80 bits no se adivinan ni desde muchas direcciones. Vive en memoria,
// de cada proceso, además del límite por IP de los formularios.

const maxBrakeKeys = 10000

type brakeKey struct {
	user   uuid.UUID
	origin string
}

type brakeState struct {
	tries int
	since time.Time
}

type brake struct {
	mu   sync.Mutex
	keys map[brakeKey]brakeState
}

// take gasta un intento antes de mirar el código. ok es false si no queda ninguno. until es cuándo acaba la ventana y last
// dice que este intento es el último que cabe en ella.
func (b *brake) take(k brakeKey, now time.Time) (until time.Time, last, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.keys[k]
	if st.tries == 0 || now.Sub(st.since) >= LockFor {
		st = brakeState{since: now}
	}
	until = st.since.Add(LockFor)
	if st.tries >= MaxAttempts {
		return until, false, false
	}
	st.tries++
	if b.keys == nil || len(b.keys) >= maxBrakeKeys {
		b.keys = map[brakeKey]brakeState{}
	}
	b.keys[k] = st
	return until, st.tries == MaxAttempts, true
}

// refund devuelve el intento de un código que valió o que no se llegó a mirar.
func (b *brake) refund(k brakeKey) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if st, ok := b.keys[k]; ok && st.tries > 0 {
		st.tries--
		b.keys[k] = st
	}
}
