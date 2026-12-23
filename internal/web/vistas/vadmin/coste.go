package vadmin

// Cuánto costó un issue o un plan en su ficha, y los issues más caros en las estadísticas (internal/issues/coste.go). Solo
// para miembros, como el gasto: quien arma la página no lo lee para los demás.

import (
	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
)

// costTimeText es lo que pasó desde la cola hasta que entró.
func costTimeText(c issues.IssueCost) string {
	d, known := c.QueueToLand()
	if !known {
		return "no consta"
	}
	return vbase.FmtDur(d.Milliseconds())
}

// costTakesText reparte las tomas: «2 lo terminaron · 1 sin éxito».
func costTakesText(c issues.IssueCost) string {
	out := ""
	add := func(n int, one, many string) {
		if n == 0 {
			return
		}
		if out != "" {
			out += " · "
		}
		out += vbase.Plural(n, one, many)
	}
	add(c.Finished, "lo terminó", "lo terminaron")
	add(c.Failed, "sin éxito", "sin éxito")
	add(c.Relays, "relevo", "relevos")
	add(c.Removed, "retirada", "retiradas")
	add(len(c.Holders), "en curso", "en curso")
	return out
}
