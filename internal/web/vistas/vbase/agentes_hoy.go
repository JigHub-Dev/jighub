package vbase

import (
	"slices"
	"time"
)

// AgentDay es lo de hoy de un agente en la lista.
type AgentDay struct {
	Stops       []string // topes y presupuestos que lo tienen frenado
	OffHours    bool
	LastTx      int64
	LastAt      time.Time
	LastProject string // «organización/proyecto»
	Changes     int
	Reverted    int
	Tokens      int64
	TokenWarn   string // sus tokens vencen pronto o no le queda ninguno
	Questions   int
}

// Needs dice si hay algo que una persona tiene que mirar. La pausa y la parada las puso alguien: no cuentan.
func (d AgentDay) Needs() bool {
	return len(d.Stops) > 0 || d.Reverted > 0 || d.Questions > 0 || d.TokenWarn != ""
}

func NeedsRank(a AgentRow) int {
	if a.DayUnread || a.Day != nil && a.Day.Needs() { // lo que no se pudo leer no se esconde
		return 0
	}
	return 1
}

// Shown son las filas que se enseñan: todas, o solo las que piden atención (?ver=atencion).
func (vm AgentsVM) Shown() []AgentRow {
	if !vm.OnlyNeeds {
		return vm.Agents
	}
	return slices.DeleteFunc(slices.Clone(vm.Agents), func(a AgentRow) bool { return NeedsRank(a) != 0 })
}
