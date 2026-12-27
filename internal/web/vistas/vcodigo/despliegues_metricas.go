package vcodigo

import (
	"context"
	"time"

	"jighub/internal/deployments"
	"jighub/internal/textos"
)

// leadText es la mediana «del tronco al entorno» como se lee.
func leadText(ctx context.Context, d time.Duration) string {
	switch {
	case d < time.Hour:
		return textos.EntregaBMinutos.T(ctx, int(d.Minutes()))
	case d < 48*time.Hour:
		return textos.EntregaBHoras.T(ctx, int(d.Hours()))
	}
	return textos.EntregaBDias.T(ctx, int(d.Hours()/24))
}

func statsRate(ctx context.Context, s deployments.Stats) string {
	return textos.EntregaBTasa.T(ctx, s.FailureRate()*100)
}

func statsPerWeek(ctx context.Context, s deployments.Stats) string {
	return textos.EntregaBPorSemana.T(ctx, s.PerWeek())
}
