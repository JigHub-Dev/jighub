package web

// «Cuánto queda» en la pantalla Enjambre: a qué hora se acabaría el trabajo o el presupuesto (internal/prevision).

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/prevision"
	"jighub/internal/web/vistas/vbase"
)

// swarmForecast es la previsión del proyecto. Quien llama ya comprobó que mira un miembro, y para todos es la misma: se guarda
// unos segundos por proyecto, porque la pantalla se sondea. nil: nada que decir, o no se pudo leer.
func (s *Server) swarmForecast(ctx context.Context, ref vbase.ProjectRef) *prevision.Forecast {
	f, err := memo(s.cache, "prevision:"+ref.Project.ID.String(), 30*time.Second, func() (*prevision.Forecast, error) {
		return prevision.Sources{Q: s.q, Budgets: s.budgets, Issues: s.issues}.Load(ctx, ref.Project, convProject(ref))
	})
	if err != nil {
		slog.WarnContext(ctx, "web: previsión del enjambre", "proyecto", ref.Project.Slug, "error", err)
		return nil
	}
	return f
}
