package vadmin

// Cuánto costó un issue o un plan en su ficha, y los issues más caros en las estadísticas (internal/issues/coste.go). Solo
// para miembros, como el gasto: quien arma la página no lo lee para los demás.

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// costTimeText es lo que pasó desde la cola hasta que entró.
func costTimeText(ctx context.Context, c issues.IssueCost) string {
	d, known := c.QueueToLand()
	if !known {
		return textos.OrgCNoConsta.T(ctx)
	}
	return DurIn(ctx, vbase.FmtDur(d.Milliseconds()))
}

// costTakesText reparte las tomas: «2 lo terminaron · 1 sin éxito».
func costTakesText(ctx context.Context, c issues.IssueCost) string {
	out := ""
	add := func(n int, what idioma.Plural) {
		if n == 0 {
			return
		}
		if out != "" {
			out += " · "
		}
		out += what.T(ctx, n)
	}
	add(c.Finished, textos.OrgCNLoTerminaron)
	add(c.Failed, textos.OrgCNSinExito)
	add(c.Relays, textos.OrgCNRelevos)
	add(c.Removed, textos.OrgCNRetiradas)
	add(len(c.Holders), textos.OrgCNEnCurso)
	return out
}
