package vrevision

import (
	"jighub/internal/aparatos"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

func AgentUseText(x *aparatos.AgentSummary) string {
	used := "Sin usar"
	if !x.LastUsed.IsZero() {
		used = "Usado el " + vbase.Fecha(x.LastUsed)
	}
	return used + " · " + vbase.Plural(x.Credentials, "credencial vigente", "credenciales vigentes")
}

func AgentTransferText(x *aparatos.AgentSummary) string {
	if x.TransferTo == "" {
		return ""
	}
	return "Traspaso pendiente: esperando a que acepte @" + x.TransferTo + " (vence " + vbase.Fecha(x.TransferUntil) + ")"
}

// agentReachShown son cuántos sitios se nombran en la lista.
const agentReachShown = 4

func AgentReachText(x *aparatos.AgentSummary) string {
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
		text += " y " + vbase.Plural(n, "sitio más", "sitios más")
	}
	return text
}

func AgentPendingText(x *aparatos.AgentSummary) string {
	var out []string
	add := func(n int, one, many string) {
		if n > 0 {
			out = append(out, vbase.Plural(n, one, many))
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
