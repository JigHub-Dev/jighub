package proposals

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/candado"
	"jighub/internal/textos"
)

// cerrojoPropuesta deja trabajar en el tronco de una propuesta a uno solo: el mutex ordena dentro del proceso y el cerrojo de
// PostgreSQL, entre los dos procesos que hay mientras se actualiza jighub (el que se apaga todavía puede estar subiendo o uniendo).
type cerrojoPropuesta struct {
	s        *Service
	id       uuid.UUID
	interior bool // el de la versión: se toma con el de la propuesta o el de una sugerencia en la mano (candado.Interior)
	mu       *sync.Mutex
	c        *candado.Cerrojo // lo escribe y lee quien tiene mu
	// sinSitio: el último intento no llegó a preguntar por el cerrojo (sin conexión libre a la base, o en el tope de cerrojos del
	// proceso). No es que alguien la esté subiendo o uniendo.
	sinSitio atomic.Bool
}

// crowdedWait es lo que se pide esperar antes de repetir lo que no se hizo por estar jighub ocupado.
const crowdedWait = 5 * time.Second

// ocupada es el error de no haber conseguido el cerrojo: enCurso si otro la tiene y, si no se pudo ni preguntar, que jighub
// está ocupado y hay que repetir.
func (l *cerrojoPropuesta) ocupada(enCurso error) error {
	if !l.sinSitio.Load() {
		return enCurso
	}
	err := diTexto(textos.RevisionPropuestasSinSitio)
	err.Retry, err.Busy = crowdedWait, true
	return err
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

// ocupadaAlAprobar es ocupada para quien aprobaba lo retenido (approvals).
func (l *cerrojoPropuesta) ocupadaAlAprobar() error {
	if l.sinSitio.Load() {
		return approvals.ErrCrowded
	}
	return approvals.ErrBusy
}

// TryLock toma la propuesta solo si está libre.
func (l *cerrojoPropuesta) TryLock() bool {
	if !l.mu.TryLock() {
		return false
	}
	ctx, cancel := context.WithTimeout(l.base(), 5*time.Second)
	defer cancel()
	c, err := candado.Intentar(ctx, l.s.pool, l.nombre())
	l.sinSitio.Store(err != nil)
	if err != nil || c == nil {
		// Quien espera se queda con «se está uniendo»: si lo que falló es la base, que conste.
		if err != nil && !errors.Is(err, candado.ErrLleno) {
			slog.Warn("propuestas: no se pudo pedir el cerrojo", "propuesta", l.id, "error", err)
		}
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
