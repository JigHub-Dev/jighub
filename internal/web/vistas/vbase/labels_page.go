package vbase

import (
	"jighub/internal/labels"
)

// nombresSwatch es cómo se dice cada uno: un código hexadecimal leído en voz alta no dice qué color es.
var NombresSwatch = map[string]string{
	"dc2626": "Rojo", "ea580c": "Naranja", "ca8a04": "Ámbar", "16a34a": "Verde", "0891b2": "Cian",
	"2563eb": "Azul", "7c3aed": "Violeta", "c026d3": "Fucsia", "db2777": "Rosa", "6b7280": "Gris",
}

// LabelsVM es el dato de la página de etiquetas del proyecto.
type LabelsVM struct {
	Page
	Labels      []labels.Label
	CanEdit     bool // mantenedor: renombrar, tapar heredadas, fusionar y añadir el juego
	CanAdd      bool // quien colabora: crear, color y descripción, y borrar a la papelera
	CanEditOrg  bool // dueño de la organización: el juego heredado
	Prefill     labels.Input
	PrefillOrg  bool // vuelve de un intento de crearla para toda la organización
	Swatches    []string
	OrgName     string
	ProjectOnly int
	Missing     []labels.Input // del juego de la organización que el proyecto no tiene (solo para quien gestiona etiquetas)
}
