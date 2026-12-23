package vbase

import (
	"strings"
	"time"
)

// ZoneRow es una zona protegida que tocó un cambio.
type ZoneRow struct {
	Name     string
	Patterns []string // patrones de la zona; de la aprobación o, si no, de la política vigente
	Matched  []string // rutas del cambio que la dispararon (de la aprobación)
	More     int      // rutas que no caben en Matched
	Checked  bool     // el servidor corrió la comprobación de la zona al unir
	CheckMs  int64
}

// ChangeApproval es la aprobación por la que entró un cambio.
type ChangeApproval struct {
	ID     string
	By     string
	At     time.Time
	Reason string
	Why    []string // motivos que no son una zona: comando sensible, configuración
}

// ZoneNote es la nota de la vista de archivo: la ruta está en una zona protegida.
type ZoneNote struct {
	Zones []string // nombres, en el orden de la política
	Rules []string // patrones que coincidieron con la ruta
}

// Name une los nombres de las zonas para la frase de la nota.
func (n ZoneNote) Name() string { return strings.Join(n.Zones, ", ") }
