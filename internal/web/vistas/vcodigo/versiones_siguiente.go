package vcodigo

import (
	"context"
	"jighub/internal/releases"
	"jighub/internal/textos"
	"strconv"
)

// staleTag dice si la etiqueta es la que propuso jighub para otro @N o para otro tronco.
func (vm RelFormVM) StaleTag(tx uint64) bool {
	return vm.AutoTag != "" && vm.Tag == vm.AutoTag && vm.AutoTagFor != RelAutoKey(vm.Trunk, tx)
}

// nextRef es el @N de un cambio de los que deciden el número, con su propuesta si la tiene.
func nextRef(ctx context.Context, c releases.NextChange) string {
	ref := releases.TxRef(c.Trunk, c.Tx)
	if c.Proposal > 0 {
		ref += " (" + textos.RevisionUnionMarcaPropuesta.T(ctx, c.Proposal) + ")"
	}
	return ref
}

// nextHref lleva a ese cambio; vacío si solo existe en el tronco de una versión.
func nextHref(base string, c releases.NextChange) string {
	switch {
	case c.Proposal > 0:
		return base + "/propuestas/" + strconv.Itoa(c.Proposal)
	case c.Trunk != "":
		return ""
	}
	return base + "/cambio/" + strconv.FormatUint(c.Tx, 10)
}

func nextLabels(ctx context.Context, c releases.NextChange) string {
	if len(c.Labels) == 0 {
		return ""
	}
	return " (" + textos.NombresEtiquetas(ctx, c.Labels) + ")"
}
