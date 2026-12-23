package vbase

import (
	"jighub/internal/proposals"
)

func dependencyState(state string) string {
	switch state {
	case proposals.StateMerged:
		return "ya entró"
	case proposals.StateClosed:
		return "cerrada sin unir"
	case proposals.StateDraft:
		return "borrador"
	case proposals.StateReverted:
		return "entró y se revirtió"
	}
	return "abierta"
}
