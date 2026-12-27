package vbase

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/labels"
	"jighub/internal/textos"
)

// nombresSwatch es cómo se dice cada uno: un código hexadecimal leído en voz alta no dice qué color es.
var nombresSwatch = map[string]idioma.Texto{
	"dc2626": textos.IssuesIEtqRojo,
	"ea580c": textos.IssuesIEtqNaranja,
	"ca8a04": textos.IssuesIEtqAmbar,
	"16a34a": textos.IssuesIEtqVerde,
	"0891b2": textos.IssuesIEtqCian,
	"2563eb": textos.IssuesIEtqAzul,
	"7c3aed": textos.IssuesIEtqVioleta,
	"c026d3": textos.IssuesIEtqFucsia,
	"db2777": textos.IssuesIEtqRosa,
	"6b7280": textos.IssuesIEtqGris,
}

// NombreSwatch es el nombre del color en el idioma de ctx; vacío si no es uno de los ofrecidos.
func NombreSwatch(ctx context.Context, color string) string { return nombresSwatch[color].T(ctx) }

// NombresSwatch son los mismos nombres en español, por color.
var NombresSwatch = func() map[string]string {
	m := make(map[string]string, len(nombresSwatch))
	for k, t := range nombresSwatch {
		m[k] = t.En(idioma.ES)
	}
	return m
}()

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
