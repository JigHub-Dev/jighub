package web

// Los agentes de un vistazo en sus listas (internal/aparatos/agentes.go): solo de los que quien mira gestiona.

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) summarizeAgents(r *http.Request, c accounts.Caller, rows []vbase.AgentRow) {
	var ids []uuid.UUID
	for _, row := range rows {
		if row.Href != "" { // sin enlace no lo gestiona: nada de su actividad
			ids = append(ids, row.User.ID)
		}
	}
	found, err := aparatos.New(s.pool, s.authz).Summaries(r.Context(), c.Actor, ids)
	if err != nil { // la lista sale igual, sin el resumen
		slog.WarnContext(r.Context(), "agentes: no se pudo resumir", "error", err)
		return
	}
	for i := range rows {
		if x, ok := found[rows[i].User.ID]; ok {
			rows[i].Summary = &x
		}
	}
}
