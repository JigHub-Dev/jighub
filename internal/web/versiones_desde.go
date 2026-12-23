package web

import (
	"strconv"

	"jighub/internal/releases"
	"jighub/internal/trunks"
	"jighub/internal/web/ui"
)

// relTxHref es a dónde lleva el @N de una versión o de uno de sus cambios: en principal, a su ficha; en otro tronco, a lo que
// cambió allí.
func relTxHref(projBase, trunk string, tx uint64) string {
	if releases.TrunkName(trunk) == trunks.Principal {
		return txHref(projBase, tx)
	}
	return ui.TrunkChangeHref(projBase, trunk, tx)
}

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

// relAutoKey es el cambio hasta el que llega un borrador de notas, con su tronco si no es principal.
func relAutoKey(trunk string, tx uint64) string {
	if releases.TrunkName(trunk) == trunks.Principal {
		return strconv.FormatUint(tx, 10)
	}
	return releases.TxRef(trunk, tx)
}

// relSinceCount es cuántos cambios han entrado en principal después del @N de una versión publicada (el «N commits to main since
// this release» de GitHub). principal es lineal, así que basta con la punta. De un borrador, de una versión de otro tronco o sin
// saber la punta no se cuenta nada.
func relSinceCount(r releases.Release, st *Status) uint64 {
	if st == nil || r.Draft || r.Tx == 0 || (r.Trunk != "" && r.Trunk != "principal") || st.Tip <= r.Tx {
		return 0
	}
	return st.Tip - r.Tx
}

// relSinceHref compara el @N de la versión con la punta.
func relSinceHref(projBase string, r releases.Release, st *Status) string {
	return projBase + "/comparar/" + rangeSeg("", r.Tx, st.Tip)
}

func relSinceText(n uint64) string {
	return plural(int(n), "cambio", "cambios") + " en principal desde entonces"
}
