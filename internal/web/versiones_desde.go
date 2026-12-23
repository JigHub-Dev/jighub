package web

import (
	"jighub/internal/releases"
)

// relAfter dice si la versión a va después de b: llega más lejos en principal o, naciendo del mismo sitio, más lejos en su tronco.
func relAfter(a, b releases.Release) bool {
	if a.Position() != b.Position() {
		return a.Position() > b.Position()
	}
	if a.OnPrincipal() != b.OnPrincipal() {
		return !a.OnPrincipal()
	}
	return a.Tx > b.Tx
}

// relOlder dice si desde h se pueden generar las notas de rel.
func relOlder(h, rel releases.Release) bool {
	switch {
	case h.ID == rel.ID:
		return false
	case releases.TrunkName(h.Trunk) == releases.TrunkName(rel.Trunk):
		return h.Tx < rel.Tx
	case rel.OnPrincipal():
		return h.Position() < rel.Tx
	case h.OnPrincipal():
		return h.Tx <= rel.BaseTx
	}
	return h.BaseTx < rel.BaseTx
}
