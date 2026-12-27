package vrevision

import (
	"context"
	"jighub/internal/llevar"
	"jighub/internal/textos"
	"strconv"
	"strings"
)

// backportState es cómo está una petición, dicho.
func backportState(ctx context.Context, b llevar.Backport, merged bool) string {
	switch b.State {
	case llevar.BackportDone:
		if b.As > 0 {
			return textos.RevisionPropuestasEntroComo.T(ctx, "@"+strconv.FormatUint(b.As, 10))
		}
		return textos.RevisionPropuestasYaTenia.T(ctx)
	case llevar.BackportHeld:
		return textos.RevisionPropuestasEsperaZonaProtegida.T(ctx)
	case llevar.BackportFailed:
		if reason := strings.TrimSpace(b.Reason); reason != "" {
			return textos.RevisionPropuestasNoEntroPorque.T(ctx, reason)
		}
		return textos.RevisionPropuestasNoEntroCorto.T(ctx)
	}
	if b.Reason != "" {
		return textos.RevisionPropuestasEnEspera.T(ctx, strings.TrimSpace(b.Reason))
	}
	if merged {
		return textos.RevisionPropuestasLlevandose.T(ctx)
	}
	return textos.RevisionPropuestasSeLlevara.T(ctx)
}
