package vrevision

import (
	"jighub/internal/web/vistas/vbase"
)

// AgentTrunksVM es la página.
type AgentTrunksVM struct {
	vbase.Page
	Handle, Base  string // Base: la página del agente
	Value, Status string
	Error         string
	Set           bool
	ByJig         bool // jig entiende el permiso por tronco: el límite vale también para lo que entra con jig
}
