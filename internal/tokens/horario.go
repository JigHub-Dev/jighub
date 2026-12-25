package tokens

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/horario"
	"jighub/internal/store"
)

// FrenoHorario cierra la entrada de cambios a un agente fuera de su horario. A una persona no la frena, ni aunque trabaje con
// el nombre de un agente: jighub ve su cuenta.
func FrenoHorario(q horario.Reader) Freno {
	return func(ctx context.Context, actor authz.Actor, _ store.Project, ahora time.Time) (*Veto, error) {
		if actor.Kind != "agent" {
			return nil, nil
		}
		s, err := unaVez(ctx, horarioDe(actor.ID), func() (*horario.Schedule, error) { return horario.Load(ctx, q, actor.ID) })
		if err != nil || s == nil {
			return nil, err
		}
		c, err := s.At(ahora)
		if err != nil || c == nil {
			return nil, err
		}
		return &Veto{Motivo: c.Error(), Hasta: c.Until}, nil
	}
}

// horarioDe es la clave de su horario en la memoria de una petición.
type horarioDe uuid.UUID
