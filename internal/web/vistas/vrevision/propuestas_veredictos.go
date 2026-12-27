package vrevision

import (
	"context"

	"jighub/internal/textos"
)

func approvalsText(ctx context.Context, n int) string {
	if n == 1 {
		return textos.RevisionPropuestasVistoBueno.T(ctx)
	}
	return textos.RevisionPropuestasNVistosBuenos.T(ctx, n)
}
