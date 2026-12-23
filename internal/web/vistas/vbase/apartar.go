package vbase

import (
	"jighub/internal/community"
)

// ClaimBoxVM es la caja de un issue que se puede apartar o que alguien lleva.
type ClaimBoxVM struct {
	Claim    *community.TaskClaim // nil: nadie
	Mine     bool                 // quien mira puede soltarla
	CanClaim bool
	Why      string // por qué quien mira no puede
	Login    bool   // no ha entrado
	Remove   bool   // quien mantiene puede quitarla
}
