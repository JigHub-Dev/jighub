package vrevision

import (
	"jighub/internal/presupuesto"
	"jighub/internal/web/vistas/vbase"
	"strconv"
)

func AgentDayLine(d *vbase.AgentDay) string {
	out := strconv.Itoa(d.Changes) + " en 24 h"
	if d.Reverted > 0 {
		out += " · " + vbase.Plural(d.Reverted, "revertido", "revertidos")
	}
	if d.Tokens > 0 {
		out += " · " + presupuesto.Count(d.Tokens) + " tokens hoy"
	}
	return out
}
