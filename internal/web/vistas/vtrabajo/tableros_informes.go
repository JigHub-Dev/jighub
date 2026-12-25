package vtrabajo

import (
	"jighub/internal/boards"
	"jighub/internal/web/vistas/vbase"
	"strings"
	"time"
)

// BoardStatusVM es el dato de la página de informes.
type BoardStatusVM struct {
	vbase.Page
	Base, Title string
	Updates     []boards.StatusUpdate
	More        string // «Mostrar más», si quedan informes anteriores
	// Write: quien mira puede publicar (mantiene y el tablero está abierto). Borrar, además, es de una persona.
	Write  bool
	Delete bool
}

func statusTone(s string) string {
	switch s {
	case boards.StatusOffTrack:
		return "peligro"
	case boards.StatusAtRisk:
		return "aviso"
	}
	return ""
}

func statusIcon(s string) string {
	switch s {
	case boards.StatusOffTrack, boards.StatusAtRisk:
		return "triangle-alert"
	case boards.StatusInactive:
		return "clock"
	}
	return "circle-check"
}

// statusLines son los párrafos de un informe: texto tal cual, sin marcado.
func statusLines(body string) []string {
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// statusDates es «del 1 ene 2027 al 3 feb 2027», o la que haya.
func statusDates(u boards.StatusUpdate, fecha func(time.Time) string) string {
	switch {
	case u.StartsOn != nil && u.TargetOn != nil:
		return "Del " + fecha(*u.StartsOn) + " al " + fecha(*u.TargetOn)
	case u.StartsOn != nil:
		return "Empezó el " + fecha(*u.StartsOn)
	case u.TargetOn != nil:
		return "Para el " + fecha(*u.TargetOn)
	}
	return ""
}
