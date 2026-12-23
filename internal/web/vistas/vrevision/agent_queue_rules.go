package vrevision

import (
	"jighub/internal/web/vistas/vbase"
)

// AgentQueueRulesVM es la página.
type AgentQueueRulesVM struct {
	vbase.Page
	Handle, Base    string // Base: la página del agente
	Labels, Folders string // una por línea
	Status, Error   string
	Set             bool
}
