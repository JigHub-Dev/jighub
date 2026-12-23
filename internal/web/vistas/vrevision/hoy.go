package vrevision

import (
	"jighub/internal/hoy"
	"jighub/internal/web/vistas/vbase"
)

// TodayVM es el dato de la página «Hoy».
type TodayVM struct {
	vbase.Page
	S     hoy.Summary
	Every string // cada cuánto llega el correo (notify.EveryNever…)
	Mail  bool   // la instalación envía correo
	// A qué hora y en qué zona, y de qué proyectos: ninguno marcado son todos.
	Hour    int
	Zone    string
	Choices []TodayChoice
}

// TodayChoice es un proyecto del que se puede pedir el correo.
type TodayChoice struct {
	ID, Name string
	On       bool
}
