package web

import "jighub/internal/releases"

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
