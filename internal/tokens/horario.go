package tokens

import (
	"context"
	"time"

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
		c, err := horario.Check(ctx, q, actor.ID, ahora)
		if err != nil || c == nil {
			return nil, err
		}
		return &Veto{Motivo: c.Error(), Hasta: c.Until}, nil
	}
}
