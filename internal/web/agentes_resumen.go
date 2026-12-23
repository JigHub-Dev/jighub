package web

// Los agentes de un vistazo en sus listas (internal/aparatos/agentes.go): solo de los que quien mira gestiona.

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/aparatos"
)

func (s *Server) summarizeAgents(r *http.Request, c accounts.Caller, rows []AgentRow) {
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

func agentUseText(x *aparatos.AgentSummary) string {
	used := "Sin usar"
	if !x.LastUsed.IsZero() {
		used = "Usado el " + fecha(x.LastUsed)
	}
	return used + " · " + plural(x.Credentials, "credencial vigente", "credenciales vigentes")
}

func agentTransferText(x *aparatos.AgentSummary) string {
	if x.TransferTo == "" {
		return ""
	}
	return "Traspaso pendiente: esperando a que acepte @" + x.TransferTo + " (vence " + fecha(x.TransferUntil) + ")"
}

// agentReachShown son cuántos sitios se nombran en la lista.
const agentReachShown = 4

func agentReachText(x *aparatos.AgentSummary) string {
	all := append(append([]aparatos.Reach{}, x.Orgs...), x.Projects...)
	if len(all) == 0 {
		return ""
	}
	var names []string
	for _, a := range all[:min(len(all), agentReachShown)] {
		names = append(names, a.Name+" ("+strings.ToLower(a.Role.Label())+")")
	}
	text := "Llega a " + strings.Join(names, ", ")
	if n := len(all) - agentReachShown; n > 0 {
		text += " y " + plural(n, "sitio más", "sitios más")
	}
	return text
}

func agentPendingText(x *aparatos.AgentSummary) string {
	var out []string
	add := func(n int, one, many string) {
		if n > 0 {
			out = append(out, plural(n, one, many))
		}
	}
	add(x.Pending.Issues, "issue asignado", "issues asignados")
	add(x.Pending.Queue, "tomado de la cola", "tomados de la cola")
	add(x.Pending.Proposals, "propuesta abierta", "propuestas abiertas")
	add(x.Pending.Reviews, "revisión pedida", "revisiones pedidas")
	add(x.Pending.Questions, "pregunta sin contestar", "preguntas sin contestar")
	if len(out) == 0 {
		return ""
	}
	return "Pendiente: " + strings.Join(out, ", ")
}
