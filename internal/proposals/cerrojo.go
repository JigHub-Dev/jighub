package proposals

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"jighub/internal/candado"
)

// cerrojoPropuesta deja trabajar en el tronco de una propuesta a uno solo: el mutex ordena dentro del proceso y el cerrojo de
// PostgreSQL, entre los dos procesos que hay mientras se actualiza jighub (el que se apaga todavía puede estar subiendo o uniendo).
type cerrojoPropuesta struct {
	s        *Service
	id       uuid.UUID
	interior bool // el de la versión: se toma con el de la propuesta o el de una sugerencia en la mano (candado.Interior)
	mu       *sync.Mutex
	c        *candado.Cerrojo // lo escribe y lee quien tiene mu
}

// esperaCerrojo es lo más que se espera al otro proceso antes de seguir solo con el mutex propio.
const esperaCerrojo = 15 * time.Minute

func (s *Service) lockFor(id uuid.UUID) *cerrojoPropuesta { return s.lockAs(id, false) }

// lockAs da el cerrojo de id. Cada id se pide siempre de la misma manera.
func (s *Service) lockAs(id uuid.UUID, interior bool) *cerrojoPropuesta {
	s.short.mu.Lock()
	defer s.short.mu.Unlock()
	if s.short.locks == nil {
		s.short.locks = map[uuid.UUID]*cerrojoPropuesta{}
	}
	m := s.short.locks[id]
	if m == nil {
		m = &cerrojoPropuesta{s: s, id: id, interior: interior, mu: &sync.Mutex{}}
		s.short.locks[id] = m
	}
	return m
}

func (l *cerrojoPropuesta) nombre() string { return candado.Propuesta(l.id) }

func (l *cerrojoPropuesta) base() context.Context {
	if l.interior {
		return candado.Interior(context.Background())
	}
	return context.Background()
}

// Lock espera a quien tenga la propuesta.
func (l *cerrojoPropuesta) Lock() {
	l.mu.Lock()
	ctx, cancel := context.WithTimeout(l.base(), esperaCerrojo)
	defer cancel()
	c, err := candado.Esperar(ctx, l.s.pool, l.nombre())
	if err != nil {
		slog.Warn("propuestas: sin cerrojo entre procesos", "propuesta", l.id, "error", err)
	}
	l.c = c
}

// TryLock toma la propuesta solo si está libre.
func (l *cerrojoPropuesta) TryLock() bool {
	if !l.mu.TryLock() {
		return false
	}
	ctx, cancel := context.WithTimeout(l.base(), 5*time.Second)
	defer cancel()
	c, err := candado.Intentar(ctx, l.s.pool, l.nombre())
	if err != nil || c == nil {
		l.mu.Unlock()
		return false
	}
	l.c = c
	return true
}

// LockWithin toma la propuesta si queda libre antes de d.
func (l *cerrojoPropuesta) LockWithin(d time.Duration) bool {
	for end := time.Now().Add(d); ; time.Sleep(50 * time.Millisecond) {
		if l.TryLock() {
			return true
		}
		if time.Now().After(end) {
			return false
		}
	}
}

// Unlock la suelta.
func (l *cerrojoPropuesta) Unlock() {
	l.c.Soltar(context.Background())
	l.c = nil
	l.mu.Unlock()
}
