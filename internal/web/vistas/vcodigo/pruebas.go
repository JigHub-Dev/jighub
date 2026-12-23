package vcodigo

import (
	"fmt"
	"jighub/internal/jigd"
	"jighub/internal/web/vistas/vbase"
)

// runTxt nombra una corrida: su número, su alcance y la punta que probó.
func runTxt(r jigd.Run) string {
	return fmt.Sprintf("%d · %s · @%d", r.RunID, vbase.ScopeTxt(r.Scope), r.Tip)
}

// positionTxt explica en una frase dónde está el cambio respecto al verde. jig da por revertido también lo que se deshizo a mano:
// que fue el servidor solo se dice si st lo sabe.
func PositionTxt(c jigd.Coverage, st *vbase.Status) (kind, label, detail string) {
	switch c.Position {
	case "before_green":
		return "ok", "cubierto por el verde", "Una corrida que pasó ya lo incluye."
	case "reverted":
		if st != nil && st.ByVerifier[st.Reverts[c.Tx]] {
			return "peligro", "revertido", "Las pruebas fallaron y el servidor lo revirtió."
		}
		return "peligro", "revertido", "Se deshizo en el tronco."
	}
	if c.FailedIn != nil {
		return "aviso", "una corrida que falló lo juzgó", "Todavía no lo cubre ninguna corrida que pase."
	}
	if st != nil && st.SinRunner() {
		return "neutro", "sin probar", st.AvisoSinRunner()
	}
	return "neutro", "sin probar", "Ninguna corrida lo ha cubierto todavía."
}
