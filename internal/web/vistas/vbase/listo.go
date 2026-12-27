package vbase

import (
	"context"

	"jighub/internal/listo"
	"jighub/internal/textos"
)

// SwarmReadyVM es el dato de la pantalla.
type SwarmReadyVM struct {
	Page
	R     listo.Report
	Base  string // la dirección de esta pantalla, sin consulta
	Error string // las horas pedidas no valían
}

// readyHours son los plazos que ofrece la pantalla.
var readyHours = []int{8, listo.DefaultHours, 14, 24}

func readyHoursLabel(ctx context.Context, n int) string { return textos.OrgDReadyHours.T(ctx, n) }

// readyOf separa lo de un peso, en su orden.
func readyOf(r listo.Report, level listo.Level) []listo.Item {
	var out []listo.Item
	for _, i := range r.Items {
		if i.Level == level {
			out = append(out, i)
		}
	}
	return out
}
