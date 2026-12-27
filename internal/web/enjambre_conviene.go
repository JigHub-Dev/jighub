package web

// «Qué agente conviene» (Enjambre, solo miembros): por agente, el gasto que declaró y cuánto de lo que entró sigue en pie a
// los 7 y a los 30 días (internal/estadisticas). No puntúa, no ordena por resultado y no reparte trabajo.

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/estadisticas"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vrevision"
)

// swarmSuits: quien llama comprueba antes que mira un miembro.
func (s *Server) swarmSuits(ctx context.Context, ref vbase.ProjectRef) *vrevision.SuitsVM {
	informe, err := estadisticas.CargarPie(ctx, s.q, ref.Project.ID, time.Now())
	if err != nil {
		slog.WarnContext(ctx, "enjambre: qué agente conviene sin leer", "proyecto", ref.Project.Slug, "error", err)
		return &vrevision.SuitsVM{Unread: true}
	}
	return &vrevision.SuitsVM{EnPie: informe}
}
