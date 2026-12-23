package vrevision

import (
	"jighub/internal/estadisticas"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
)

// revisionFilas pone el total antes de cada clase de autor.
func revisionFilas(r estadisticas.Revision) []estadisticas.GrupoRevision {
	return append([]estadisticas.GrupoRevision{r.Total}, r.Grupos...)
}

// esperaTexto es la mediana y el percentil 90 de una espera con de cuántos sale.
func esperaTexto(e estadisticas.Espera) string {
	if e.N == 0 {
		return "sin datos"
	}
	return vbase.FmtDur(e.Mediana.Milliseconds()) + ", p90 " + vbase.FmtDur(e.P90.Milliseconds()) + " (" + strconv.Itoa(e.N) + ")"
}

// turnoTexto dice a quién se espera y desde hace cuánto.
func turnoTexto(t estadisticas.Turno, ahora time.Time) string {
	var s string
	switch t.Papel {
	case estadisticas.EsperaZona:
		s = "Aprobación de una zona protegida"
	case estadisticas.EsperaAutor:
		s = "Cambios de " + t.Cuenta
	case estadisticas.EsperaRevisor:
		s = "Revisión de " + t.Cuenta
	case estadisticas.EsperaUnir:
		s = "Que alguien la una"
	default:
		s = "Que alguien la revise"
	}
	if t.Cuenta != "" && t.Clase == estadisticas.DeAgente {
		s += " (agente)"
	}
	return s + ", hace " + vbase.FmtDur(ahora.Sub(t.Desde).Milliseconds())
}
