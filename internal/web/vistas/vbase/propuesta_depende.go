package vbase

import (
	"context"

	"jighub/internal/proposals"
	"jighub/internal/textos"
)

func dependencyState(ctx context.Context, state string) string {
	switch state {
	case proposals.StateMerged:
		return textos.RevisionPropuestasDepYaEntro.T(ctx)
	case proposals.StateClosed:
		return textos.RevisionPropuestasDepCerradaSinUnir.T(ctx)
	case proposals.StateDraft:
		return textos.RevisionPropuestasDepBorrador.T(ctx)
	case proposals.StateReverted:
		return textos.RevisionPropuestasDepRevertida.T(ctx)
	}
	return textos.RevisionPropuestasDepAbierta.T(ctx)
}
