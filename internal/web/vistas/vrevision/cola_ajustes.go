package vrevision

import (
	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
)

// QueueLimitsVM es la pantalla.
type QueueLimitsVM struct {
	PS     vbase.ProjectSettingsVM
	Fields []QueueLimitField
	Alert  string
	// WaitOnClash: con solo tareas que comparten carpetas con alguien, esperar en vez de repartirlas avisando.
	WaitOnClash bool
	// Breaker es el cortacircuitos guardado; apagado, sus dos cifras van a cero.
	Breaker issues.Breaker
	// BreakerAlert dice por qué no se guardó; BreakerTyped es lo que se había escrito (revertidos y horas).
	BreakerAlert string
	BreakerTyped [2]string
}

// BreakerInput es lo que lleva la casilla i del cortacircuitos: lo escrito si no se guardó; si no, lo guardado.
func (vm QueueLimitsVM) BreakerInput(i int) string {
	if vm.BreakerAlert != "" {
		return vm.BreakerTyped[i]
	}
	return breakerValue([2]int{vm.Breaker.Reverts, vm.Breaker.Hours}[i])
}

// QueueLimitField es una de las cifras: lo guardado (o lo escrito), su margen y la de fábrica.
type QueueLimitField struct {
	Name, Label, Value string
	Max, Default       int
}
