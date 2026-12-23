package vrevision

import (
	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
)

// SwarmNotesVM es el dato de la página «Notas para agentes».
type SwarmNotesVM struct {
	vbase.Page
	Base         string // /org/proyecto
	Notes        []SwarmNoteRow
	Search, Path string
	All          bool
	CanWrite     bool
}

// SwarmNoteRow es una nota y cómo está.
type SwarmNoteRow struct {
	issues.SwarmNote
	State string
}
