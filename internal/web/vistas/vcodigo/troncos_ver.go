package vcodigo

import (
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
)

// trunkHref es el enlace al resumen de un tronco (o a la portada del proyecto, si es principal).
func TrunkHref(base, name string) string {
	if name == "" || name == trunks.Principal {
		return base + "/"
	}
	return base + "/troncos/ver?tronco=" + vbase.Qs(name)
}

// TrunkViewVM es la página de un tronco.
type TrunkViewVM struct {
	vbase.Page
	Base    string
	T       trunks.Trunk
	Ov      trunks.Overview
	Changes []jigd.Record
	De      map[uint64]vbase.DeLaPropuesta // por @N
	Markers []MarkerRow
	CanLand bool
	Alert   string
	// BrokenID es el incidente abierto del tronco (0: ninguno). Broken son el culpable, si BrokenCulprit, o los sospechosos.
	BrokenID      int64
	Broken        []vbase.Suspect
	BrokenCulprit bool
	// Aviso de lectura: lo que no se pudo leer de jig sin que la página deje de servir.
	Notes []string
	// Missing son los @N de principal más nuevos que el tronco no tiene, y MissingTotal cuántos faltan en total.
	Missing      []store.TrunkIndex
	MissingTotal int
	// MissingAreas dice de qué es cada uno (resumenrev.Area), MissingProgram cuántos de todos los que faltan tocan el programa
	// (los que aún no se saben cuentan) y MissingArea la zona por la que se filtra la lista («»: todos).
	MissingAreas   map[uint64]string
	MissingProgram int
	MissingArea    string
	// LastTag es la última versión publicada cortada en este tronco (vacío: ninguna), LastTx dónde y Unreleased cuántos
	// cambios entraron en él después.
	LastTag    string
	LastTx     uint64
	Unreleased uint64
}

// Lo que se mira y lo que se enseña de «qué le falta» a un tronco, como en `changes?missing_in`.
const (
	TrunkMissingWindow = 5000
	TrunkMissingRows   = 30
)
