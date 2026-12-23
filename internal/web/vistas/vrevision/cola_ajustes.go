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
}

// QueueLimitField es una de las cifras: lo guardado (o lo escrito), su margen y la de fábrica.
type QueueLimitField struct {
	Name, Label, Value string
	Max, Default       int
}
