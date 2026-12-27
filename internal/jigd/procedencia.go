package jigd

import (
	"regexp"
	"strconv"
)

// Provenance es de dónde viene un cambio retenido: lo anota jig al retenerlo, no quien lo entra.
type Provenance struct {
	// Version falta (0) en lo que retuvo un jig que no lo anotaba. Con ella, y sin Unknown, los otros dos vacíos dicen que no es ni
	// un injerto ni una reversión.
	Version int `json:"provenance_v"`
	// Unknown: sale de algo rechazado que se recuperó y jig no puede saber de dónde venía. Puede llevar trabajo de otra persona.
	Unknown     bool       `json:"provenance_unknown"`
	GraftedFrom *GraftFrom `json:"grafted_from"`
	Reverts     *uint64    `json:"reverts"`
}

// said dice si jig sabe el origen: entonces el motivo no se mira.
func (p Provenance) said() bool { return p.Version > 0 && !p.Unknown }

// Lo que jig escribe al final del motivo de un `graft` y de un `revert`. Se mira cuando jig no sabe el origen.
var (
	graftTail  = regexp.MustCompile(`\(injerto de (?:([^ ()@]+))?@([0-9]{1,9})(?:\.\.(?:[^ ()@]+)?@?([0-9]{1,9}))?\)$`)
	revertTail = regexp.MustCompile(` \(revierte @([0-9]{1,9})\)$`)
)

// Graft son los cambios de otro tronco que lleva lo retenido; nil si no es un injerto.
func (a Approval) Graft() *GraftFrom {
	if a.said() {
		return a.GraftedFrom
	}
	m := graftTail.FindStringSubmatch(a.Motive)
	if m == nil {
		return nil
	}
	g := &GraftFrom{Trunk: m[1]}
	if g.Trunk == "" {
		g.Trunk = Principal
	}
	g.From, _ = strconv.ParseUint(m[2], 10, 64)
	g.To = g.From
	if m[3] != "" {
		g.To, _ = strconv.ParseUint(m[3], 10, 64)
	}
	return g
}

// RevertOf es el @N que deshace lo retenido; 0 si no es una reversión.
func (a Approval) RevertOf() uint64 {
	if a.said() {
		if a.Reverts == nil {
			return 0
		}
		return *a.Reverts
	}
	m := revertTail.FindStringSubmatch(a.Motive)
	if m == nil {
		return 0
	}
	tx, _ := strconv.ParseUint(m[1], 10, 64)
	return tx
}
