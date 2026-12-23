package vbase

import (
	"jighub/internal/searchwatch"
)

type EvolutionVM struct {
	Page
	ID, Title, Summary, Goal string
	Sampleable               bool
	Sampling                 int
	Series                   []EvolutionSeries
	Zero                     []string // proyectos sin ninguna coincidencia en ningún punto
	More                     int
}

type EvolutionSeries struct {
	Project, Href, Now, SVG string
	Rows                    []searchwatch.Count // del más nuevo al más viejo
	Older                   int
}
