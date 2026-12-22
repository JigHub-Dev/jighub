package onboarding

// Varios trabajos de git corren a la vez (JIGHUB_MAX_IMPORTS), pero uno solo por quien paga (la organización) y por persona
// responsable: quien apunte a un servidor mudo o a un repositorio enorme ocupa su plaza, no las de todos. Importaciones y espejos
// piden el mismo turno.

import (
	"context"
	"errors"
	"sync"

	"github.com/google/uuid"
)

// ErrPersonBusy dice que la organización o la persona ya tiene otro trabajo de git corriendo, o que otro espejo tiene el turno de
// las historias muy largas (longListing): la cola lo pospone.
var ErrPersonBusy = errors.New("ya hay un trabajo de git en marcha de esta organización o persona")

// turns son las organizaciones y personas con un trabajo de git corriendo en este proceso.
var turns = struct {
	sync.Mutex
	busy map[uuid.UUID]bool
}{busy: map[uuid.UUID]bool{}}

// takeTurn aparta todas las plazas o ninguna; release las suelta. ok false: alguna está ocupada.
func takeTurn(keys ...uuid.UUID) (release func(), ok bool) {
	turns.Lock()
	defer turns.Unlock()
	for _, k := range keys {
		if turns.busy[k] {
			return nil, false
		}
	}
	for _, k := range keys {
		turns.busy[k] = true
	}
	return func() {
		turns.Lock()
		defer turns.Unlock()
		for _, k := range keys {
			delete(turns.busy, k)
		}
	}, true
}

// spendDaily gasta una plaza del cupo diario por volver a poner a git sobre un origen ajeno (reanudar una importación, encender o
// reanudar un espejo). back la devuelve si no se llegó a llamar a keep.
func (s *Service) spendDaily(ctx context.Context, by uuid.UUID) (keep, back func(), err error) {
	ref, kept := uuid.New(), false
	if err := s.Daily.Spend(ctx, by, ref); err != nil {
		return nil, nil, err
	}
	return func() { kept = true }, func() {
		if !kept {
			_ = s.Daily.Refund(ctx, ref)
		}
	}, nil
}

// listing deja leer de una en una las listas de confirmaciones de un clon, que jighub guarda en memoria mientras las recorre.
var listing = make(chan struct{}, 1)

// longListing es el turno de los espejos con más de bigChain confirmaciones de primer padre: esa lista sigue viva después de
// leerla, así que se tiene hasta que la corrida acaba. No se espera por él: quien no lo encuentra libre lo deja para después.
var longListing = make(chan struct{}, 1)

func takeListing(ctx context.Context) (release func(), err error) {
	select {
	case listing <- struct{}{}:
		return func() { <-listing }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// turnKeys son las plazas que pide un trabajo: la organización donde escribe y quien responde de quien lo pidió (la persona, o la
// persona u organización dueña si lo pidió un agente).
func (s *Service) turnKeys(ctx context.Context, org uuid.UUID, by *uuid.UUID) []uuid.UUID {
	keys := []uuid.UUID{org}
	if by == nil {
		return keys
	}
	who := *by
	if u, err := s.Q.GetUser(ctx, who); err == nil {
		switch {
		case u.ResponsibleUserID != nil:
			who = *u.ResponsibleUserID
		case u.ResponsibleOrgID != nil:
			who = *u.ResponsibleOrgID
		}
	}
	if who != org {
		keys = append(keys, who)
	}
	return keys
}
