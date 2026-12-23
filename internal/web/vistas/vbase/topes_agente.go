package vbase

import (
	"jighub/internal/topesagente"
)

// AgentLimitsVM es la sección «Topes» de la página de un agente.
type AgentLimitsVM struct {
	topesagente.State
	Failed bool
}
