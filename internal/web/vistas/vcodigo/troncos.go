package vcodigo

import (
	"jighub/internal/jigd"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
)

// MarkerRow es un marcador en la tabla. Si es móvil y ya se movió, By, At y Reason son los del último movimiento.
type MarkerRow struct {
	trunks.Marker
	Guard     string // patrón que lo protege en jighub ("" ninguno)
	Href      string
	MovedFrom uint64 // @N donde estaba antes del último movimiento (0 = no se ha movido)
	// History son los últimos movimientos de un móvil que ya se movió, del más nuevo al más viejo; la entera, por `jh marcador
	// historia`, la API y MCP.
	History []jigd.MarkEvent
}

// TrunksVM es la página de Troncos y marcadores.
type TrunksVM struct {
	vbase.Page
	Base     string
	Trunks   []trunks.Trunk
	Ov       trunks.Overview // troncos abiertos y máximo del proyecto (`[trunks] max` de jig)
	Settings trunks.Settings
	Sel      string // el tronco cuyos marcadores se enseñan ("principal" si no se pidió otro)
	SelOpen  bool   // el tronco de los marcadores admite cambios (no está cerrado)
	Markers  []MarkerRow
	// CanFollow: una persona mirando los de `principal` puede seguirlos (avisos_version.go); Following, los que sigue.
	CanFollow bool
	Following map[string]bool
	// Protected son los patrones de nombres protegidos, uno por línea.
	Protected string
	Grafts    []trunks.Graft // injertos que entraron a `principal`, los más recientes primero
	CanLand   bool
	CanSet    bool
	Tip       uint64
	Alert     string
	// Lo que se escribió en un formulario que falló.
	FName, FPurpose, FOrigin, FMarker, FKind, FTx, FReason string
	FKeep                                                  bool
}

// trunksListHref es la página de troncos, con los marcadores de `sel` si no es `principal`, y un ancla opcional.
func TrunksListHref(base, sel, frag string) string {
	h := base + "/troncos"
	if sel != "" && sel != trunks.Principal {
		h += "?tronco=" + vbase.Qs(sel)
	}
	if frag != "" {
		h += "#" + frag
	}
	return h
}

// SelectorVM es lo que pinta el selector de tronco: el tronco que se mira, los demás, y los marcadores a los que saltar.
type SelectorVM struct {
	Base    string
	Rel     string // ruta que se conserva al saltar a otro tronco o a un marcador
	Trunks  []trunks.Trunk
	Markers []MarkerRow
	Ov      trunks.Overview
	Current string
	Vista   string // a dónde lleva cada opción: «codigo» o «tronco» (selHref)
	// MarkersFailed: no se pudieron leer los marcadores; sin decirlo parecería que no hay ninguno.
	MarkersFailed bool
}
