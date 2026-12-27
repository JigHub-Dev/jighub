package vcodigo

import (
	"context"
	"fmt"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// runTxt nombra una corrida: su número, su alcance y la punta que probó.
func runTxt(ctx context.Context, r jigd.Run) string {
	scope := r.Scope
	for _, t := range []idioma.Texto{textos.CuentasDatosAlcanceCompleta, textos.CuentasDatosAlcanceAfectado, textos.CuentasDatosAlcanceEstrecha,
		textos.CuentasDatosAlcanceComprobante, textos.CuentasDatosAlcanceSinCambios} {
		if vbase.ScopeTxt(r.Scope) == t.En(idioma.ES) {
			scope = t.T(ctx)
		}
	}
	return fmt.Sprintf("%d · %s · @%d", r.RunID, scope, r.Tip)
}

// positionTxt explica en una frase dónde está el cambio respecto al verde. jig da por revertido también lo que se deshizo a mano:
// que fue el servidor solo se dice si st lo sabe.
func PositionTxt(c jigd.Coverage, st *vbase.Status) (kind, label, detail string) {
	return PositionTxtIn(textos.EntregaAES(), c, st)
}

// PositionTxtIn es PositionTxt en el idioma de ctx.
func PositionTxtIn(ctx context.Context, c jigd.Coverage, st *vbase.Status) (kind, label, detail string) {
	switch c.Position {
	case "before_green":
		return "ok", textos.EntregaCPruPorElVerde.T(ctx), textos.EntregaCPruYaIncluido.T(ctx)
	case "reverted":
		if st != nil && st.ByVerifier[st.Reverts[c.Tx]] {
			return "peligro", textos.EntregaCPruRevertido.T(ctx), textos.EntregaCPruLoRevirtio.T(ctx)
		}
		return "peligro", textos.EntregaCPruRevertido.T(ctx), textos.EntregaCPruSeDeshizo.T(ctx)
	}
	if c.FailedIn != nil {
		detail = textos.EntregaCPruSinVerde.T(ctx)
		if st != nil && st.SinVerde {
			detail = textos.SinVerdeTodavia.T(ctx)
		}
		return "aviso", textos.EntregaCPruLoJuzgoUnaFallida.T(ctx), detail
	}
	if st != nil && st.SinVerde {
		return "neutro", textos.EntregaCPruSinProbar.T(ctx), textos.SinVerdeTodavia.T(ctx)
	}
	if st != nil && st.SinRunner() {
		aviso := textos.ComunidadGenteSinRunner.T(ctx) + "."
		if st.SinConexion {
			aviso = textos.EntregaESinMaquinas.T(ctx)
		}
		return "neutro", textos.EntregaCPruSinProbar.T(ctx), aviso
	}
	return "neutro", textos.EntregaCPruSinProbar.T(ctx), textos.EntregaCPruNingunaCorrida.T(ctx)
}
