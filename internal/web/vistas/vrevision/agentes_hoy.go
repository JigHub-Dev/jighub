package vrevision

import (
	"context"

	"jighub/internal/presupuesto"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// AgentDayLine resume el día de un agente en la lista: cambios, revertidos y tokens declarados.
func AgentDayLine(ctx context.Context, d *vbase.AgentDay) string {
	out := textos.CuentasEntrarAgenteCambios.T(ctx, d.Changes)
	if d.Reverted > 0 {
		out += " · " + textos.CuentasEntrarAgenteRevertidos.T(ctx, d.Reverted)
	}
	if d.Tokens > 0 {
		out += " · " + textos.CuentasEntrarAgenteTokensHoy.T(ctx, presupuesto.Count(d.Tokens))
	}
	return out
}
