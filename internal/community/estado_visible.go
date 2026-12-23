package community

// El estado de una cuenta donde se la menciona o se le asigna algo: solo el de quien se puede ver.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/fecha"
	"jighub/internal/store"
)

// UntilShort escribe hasta cuándo dura («hasta el 5 ene 2027»); vacío si no vence. Un vencimiento a las 00:00 UTC cuenta como
// el día anterior entero, que es como lo eligió la persona.
func (s Status) UntilShort() string {
	if s.ExpiresAt.IsZero() {
		return ""
	}
	t := s.ExpiresAt.UTC()
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 && t.Nanosecond() == 0 {
		return "hasta el " + fecha.Dia(t.AddDate(0, 0, -1))
	}
	return "hasta el " + fecha.Limite(t)
}

// Short es el estado en una línea: «Fuera: de vacaciones (hasta el 5 ene 2027)».
func (s Status) Short() string {
	out := AvailabilityLabel(s.Availability)
	switch {
	case out == "":
		out = s.Message
	case s.Message != "":
		out += ": " + s.Message
	}
	if until := s.UntilShort(); out != "" && until != "" {
		out += " (" + until + ")"
	}
	return out
}

// ShownStatus es un estado que quien mira puede ver, con el dato de si la cuenta es un agente.
type ShownStatus struct {
	Status
	Agent bool
}

// VisibleStatuses es el estado vigente de esas cuentas, por usuario en minúsculas, para enseñarlo junto a su nombre. Sale solo el
// de quien tiene el perfil visible para actor, no está desactivada y no tiene un bloqueo con quien mira en ninguno de los dos
// sentidos. Se lee cada vez: lo que se oculta o se bloquea deja de salir al momento.
func (s *Service) VisibleStatuses(ctx context.Context, actor authz.Actor, handles []string) (map[string]ShownStatus, error) {
	out := map[string]ShownStatus{}
	lower := make([]string, 0, len(handles))
	for _, h := range handles {
		if h = strings.ToLower(strings.TrimPrefix(h, "@")); h != "" {
			lower = append(lower, h)
		}
	}
	got, err := s.StatusByHandles(ctx, lower)
	if err != nil || len(got) == 0 {
		return out, err
	}
	var me uuid.UUID
	blocked := map[uuid.UUID]bool{}
	if !actor.IsAnonymous() {
		viewer, err := s.q.GetUser(ctx, actor.ID)
		if err != nil {
			return out, err
		}
		me = Root(viewer)
		rows, err := s.q.ListUserBlocks(ctx, me)
		if err != nil {
			return out, err
		}
		for _, b := range rows {
			blocked[b.ID] = true
		}
	}
	for handle, st := range got {
		u, err := s.q.GetUserByHandle(ctx, handle)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return map[string]ShownStatus{}, err
		}
		if u.DisabledAt.Valid || !s.CanSeeProfile(ctx, actor, u) || blocked[u.ID] || blocked[Root(u)] {
			continue
		}
		if !actor.IsAnonymous() {
			theirs, err := s.q.ListUserBlocks(ctx, Root(u))
			if err != nil {
				return map[string]ShownStatus{}, err
			}
			if slices.ContainsFunc(theirs, func(b store.ListUserBlocksRow) bool { return b.ID == me }) {
				continue
			}
		}
		out[handle] = ShownStatus{Status: st, Agent: u.Kind == "agent"}
	}
	return out, nil
}
