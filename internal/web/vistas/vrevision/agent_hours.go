package vrevision

import (
	"jighub/internal/web/vistas/vbase"
)

// AgentHoursVM es la página.
type AgentHoursVM struct {
	vbase.Page
	Handle, Base   string // Base: la página del agente
	Zone, From, To string
	Days           []AgentHoursDay
	Set, Closed    bool
	Status, Error  string
}

// AgentHoursDay es una casilla; Value es el número de time.Weekday.
type AgentHoursDay struct {
	Value, Label string
	Checked      bool
}
