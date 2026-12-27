package vcodigo

import (
	"context"
	"strconv"

	"jighub/internal/releases"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// relTxHref es a dónde lleva el @N de una versión o de uno de sus cambios: en principal, a su ficha; en otro tronco, a lo que
// cambió allí.
func RelTxHref(projBase, trunk string, tx uint64) string {
	if releases.TrunkName(trunk) == trunks.Principal {
		return vbase.TxHref(projBase, tx)
	}
	return ui.TrunkChangeHref(projBase, trunk, tx)
}

// relAutoKey es el cambio hasta el que llega un borrador de notas, con su tronco si no es principal.
func RelAutoKey(trunk string, tx uint64) string {
	if releases.TrunkName(trunk) == trunks.Principal {
		return strconv.FormatUint(tx, 10)
	}
	return releases.TxRef(trunk, tx)
}

// relSinceCount es cuántos cambios han entrado en principal después del @N de una versión publicada (el «N commits to main since
// this release» de GitHub). principal es lineal, así que basta con la punta. De un borrador, de una versión de otro tronco o sin
// saber la punta no se cuenta nada.
func RelSinceCount(r releases.Release, st *vbase.Status) uint64 {
	if st == nil || r.Draft || r.Tx == 0 || (r.Trunk != "" && r.Trunk != "principal") || st.Tip <= r.Tx {
		return 0
	}
	return st.Tip - r.Tx
}

// relSinceHref compara el @N de la versión con la punta.
func RelSinceHref(projBase string, r releases.Release, st *vbase.Status) string {
	return projBase + "/comparar/" + vbase.RangeSeg("", r.Tx, st.Tip)
}

func relSinceText(ctx context.Context, n uint64) string {
	return textos.EntregaFVerDesdeEntonces.T(ctx, int(n))
}
