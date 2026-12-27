package vrevision

import (
	"context"
	"jighub/internal/estadisticas"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
)

// revisionFilas pone el total antes de cada clase de autor.
func revisionFilas(r estadisticas.Revision) []estadisticas.GrupoRevision {
	return append([]estadisticas.GrupoRevision{r.Total}, r.Grupos...)
}

// esperaTexto es la mediana y el percentil 90 de una espera con de cuántos sale.
func esperaTexto(ctx context.Context, e estadisticas.Espera) string {
	if e.N == 0 {
		return textos.RevisionUnionEstSinDatos.T(ctx)
	}
	return vbase.FmtDur(e.Mediana.Milliseconds()) + ", p90 " + vbase.FmtDur(e.P90.Milliseconds()) + " (" + strconv.Itoa(e.N) + ")"
}

// turnoTexto dice a quién se espera y desde hace cuánto.
func turnoTexto(ctx context.Context, t estadisticas.Turno, ahora time.Time) string {
	var s string
	switch t.Papel {
	case estadisticas.EsperaZona:
		s = textos.RevisionUnionEstZona.T(ctx)
	case estadisticas.EsperaAutor:
		s = textos.RevisionUnionEstCambiosDe.T(ctx, t.Cuenta)
	case estadisticas.EsperaRevisor:
		s = textos.RevisionUnionEstRevisionDe.T(ctx, t.Cuenta)
	case estadisticas.EsperaUnir:
		s = textos.RevisionUnionEstQueUna.T(ctx)
	default:
		s = textos.RevisionUnionEstQueRevise.T(ctx)
	}
	if t.Cuenta != "" && t.Clase == estadisticas.DeAgente {
		s += textos.RevisionUnionEstEsAgente.T(ctx)
	}
	return textos.RevisionUnionEstHace.T(ctx, s, vbase.FmtDur(ahora.Sub(t.Desde).Milliseconds()))
}
