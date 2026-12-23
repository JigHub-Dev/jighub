package vrevision

import (
	"jighub/internal/llevar"
	"strconv"
	"strings"
)

// backportState es cómo está una petición, dicho.
func backportState(b llevar.Backport, merged bool) string {
	switch b.State {
	case llevar.BackportDone:
		if b.As > 0 {
			return "entró como @" + strconv.FormatUint(b.As, 10)
		}
		return "ya tenía ese contenido"
	case llevar.BackportHeld:
		return "espera la aprobación de una zona protegida"
	case llevar.BackportFailed:
		if reason := strings.TrimSpace(b.Reason); reason != "" {
			return "no entró: " + reason
		}
		return "no entró"
	}
	if b.Reason != "" {
		return "en espera y se vuelve a probar solo: " + strings.TrimSpace(b.Reason)
	}
	if merged {
		return "llevándose"
	}
	return "se llevará al unirse"
}
