package vcuentas

import (
	"context"

	"jighub/internal/textos"
)

// untestedReason dice en palabras por qué nadie está probando.
func untestedReason(ctx context.Context, reason string) string {
	switch reason {
	case "no_runner":
		return textos.CuentasEmpresaVerifSinRunner.T(ctx)
	case "no_matching_runner":
		return textos.CuentasEmpresaVerifSinEtiquetas.T(ctx)
	}
	return reason
}
