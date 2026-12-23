package vbase

import (
	"jighub/internal/web/ui"
	"net/url"
	"strconv"
)

// trunkSlug escribe el nombre de un tronco como un solo segmento de ruta.
func TrunkSlug(name string) string { return ui.TrunkSlug(name) }

// refSeg es `@N` en principal y `tronco@N` en otro tronco.
func RefSeg(trunk string, tx uint64) string {
	if trunk == "" {
		return "@" + strconv.FormatUint(tx, 10)
	}
	return TrunkSlug(trunk) + "@" + strconv.FormatUint(tx, 10)
}

// tipSeg es la punta de otro tronco: `tronco@tip`.
func TipSeg(trunk string) string { return TrunkSlug(trunk) + "@tip" }

// rangeSeg escribe un rango del tronco: `@A..@B` en principal y `tronco@A..B` en otro.
func RangeSeg(trunk string, a, b uint64) string {
	if trunk == "" {
		return "@" + strconv.FormatUint(a, 10) + "..@" + strconv.FormatUint(b, 10)
	}
	return TrunkSlug(trunk) + "@" + strconv.FormatUint(a, 10) + ".." + strconv.FormatUint(b, 10)
}

// TxHref es el enlace a un cambio. En principal es su página (`/cambio/N`, con conversación y revisión, que viven en el índice de
// principal); en otro tronco no hay página de cambio (ui.TrunkChangeHref).
func (r ProjectRef) TxHref(tx uint64) string {
	if r.Trunk == "" {
		return TxHref(r.Base(), tx)
	}
	return ui.TrunkChangeHref(r.Base(), r.Trunk, tx)
}

// TroncoHref es la página Tronco del tronco que se mira, desde el cambio hasta (0 es la punta).
func (r ProjectRef) TroncoHref(hasta uint64) string {
	h := r.Base() + "/tronco"
	sep := "?"
	if r.Trunk != "" {
		h += sep + "tronco=" + url.QueryEscape(r.Trunk)
		sep = "&"
	}
	if hasta > 0 {
		h += sep + "hasta=" + strconv.FormatUint(hasta, 10)
	}
	return h
}

// fileBase y rawBase son las direcciones con las que un markdown resuelve sus enlaces relativos en el @tx de este tronco.
func (l CodeLinks) FileBase(tx uint64) string { return l.Base + "/archivo/" + RefSeg(l.Trunk, tx) }

func (l CodeLinks) RawBase(tx uint64) string { return l.Base + "/crudo/" + RefSeg(l.Trunk, tx) }

// TroncoVM es el aviso de «estás mirando otro tronco» que llevan las páginas de Código, Tronco e Historia.
type TroncoVM struct {
	Name       string
	Purpose    string
	Origin     string // `principal@70`; vacío si no se sabe
	Closed     bool
	Tip        uint64
	Green      uint64
	SummaryRef string // dirección de su resumen, marcadores e injertos
	Principal  string // dirección de principal
}
