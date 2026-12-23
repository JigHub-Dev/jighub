package vbase

import (
	"jighub/internal/listo"
	"strconv"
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

func readyHoursLabel(n int) string { return strconv.Itoa(n) + " horas" }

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
