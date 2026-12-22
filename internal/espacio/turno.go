package espacio

// Un cálculo a la vez por dueño, en este proceso. Medir y repartir pregunta a jig y puede tardar: quien espera su turno no tiene
// tomada ninguna conexión, y las lecturas que coinciden comparten un solo cálculo. Entre procesos manda la base (settle).

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
)

// sharedTimeout es lo más que dura un cálculo compartido, que no depende de ninguna de las peticiones que lo esperan.
const sharedTimeout = 2 * time.Minute

type gate struct {
	turn chan struct{} // una plaza: quien la tiene calcula
	next *flight       // el cálculo sin empezar al que se apuntan las lecturas; nil: no hay
}

type flight struct {
	done chan struct{}
	st   State
	err  error
}

// gateOf es el turno de un dueño. Se llama con s.mu tomado.
func (s *Service) gateOf(o Owner) *gate {
	g := s.gates[o]
	if g == nil {
		g = &gate{turn: make(chan struct{}, 1)}
		s.gates[o] = g
	}
	return g
}

// enter toma el turno de o y devuelve cómo soltarlo.
func (s *Service) enter(ctx context.Context, o Owner) (func(), error) {
	s.mu.Lock()
	g := s.gateOf(o)
	s.mu.Unlock()
	select {
	case g.turn <- struct{}{}:
		return func() { <-g.turn }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// shared es la lectura de o. Quien llega con un cálculo en marcha no recibe ese, que pudo empezar antes de lo que acaba de
// cambiar, sino el siguiente, junto con todos los que llegaron entretanto. El resultado es solo de ese dueño.
func (s *Service) shared(ctx context.Context, o Owner) (State, error) {
	s.mu.Lock()
	g := s.gateOf(o)
	f := g.next
	if f == nil {
		f = &flight{done: make(chan struct{})}
		g.next = f
		go s.fly(o, g, f)
	}
	s.mu.Unlock()
	select {
	case <-f.done:
		return f.st.clone(), f.err
	case <-ctx.Done():
		return State{}, ctx.Err()
	}
}

func (s *Service) fly(o Owner, g *gate, f *flight) {
	defer close(f.done)
	defer func() {
		if r := recover(); r != nil {
			f.err = fmt.Errorf("espacio: %v", r)
		}
	}()
	g.turn <- struct{}{} // quien espera el resultado tiene su propio plazo
	defer func() { <-g.turn }()
	s.mu.Lock()
	g.next = nil // quien llegue desde ahora quiere el siguiente
	s.mu.Unlock()
	// El plazo cuenta desde que le toca. De quien lo pidió primero no se hereda nada: ni su cancelación ni su identidad.
	ctx, cancel := context.WithTimeout(cross(context.Background()), sharedTimeout)
	defer cancel()
	f.st, f.err = s.balance(ctx, o, 0, uuid.Nil, nil)
}

// clone copia lo que quien recibe el estado podría cambiar.
func (st State) clone() State {
	st.Orgs, st.Projects = slices.Clone(st.Orgs), slices.Clone(st.Projects)
	if st.Limit != nil {
		n := *st.Limit
		st.Limit = &n
	}
	return st
}
