package vcodigo

// RangeZones es lo que se sabe de las zonas protegidas que toca un rango.
type RangeZones struct {
	Groups    []ZoneGroup
	Unchecked int    // archivos del rango sin mirar
	Note      string // qué quedó sin mirar y por qué; "" si se miraron todos o el proyecto no protege ninguna zona
	Pending   bool   // todavía se están mirando
}
