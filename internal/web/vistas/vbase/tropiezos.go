package vbase

import (
	"jighub/internal/jigd"
	"time"
)

// TropiezoEjemplo es una de las veces que se dio en este proyecto.
type TropiezoEjemplo struct {
	Agent, Message string
	At             time.Time
}

// Tropiezo es un grupo de errores, visto desde un proyecto.
type Tropiezo struct {
	ID, Op, Code, Message string
	Here, Total           int // veces en este proyecto y en todos
	Last                  time.Time
	Reopened              bool
	Resolved              *jigd.CutResolved
	Agents                []string // los que aparecen en los ejemplos de este proyecto
	Examples              []TropiezoEjemplo
	CanResolve            bool
	AdminOnly             bool // podría marcarlo, pero se da también fuera del proyecto y jig solo se lo deja a quien lo administra
}

// TropiezosVM es la pantalla Tropiezos.
type TropiezosVM struct {
	Page
	Outsider  bool
	Abiertos  []Tropiezo
	Resueltos []Tropiezo
	Total     int // cuántos grupos tiene jig para el proyecto (la lista trae 50)
	Tip       uint64
	Flash     string
	Hidden    bool // jig no entrega los tropiezos con el permiso de la persona: la página abre y lo dice
}

const TropiezoFueraDelProyecto = "Se da también fuera de este proyecto: lo marca como resuelto quien administra el servidor de jig."
