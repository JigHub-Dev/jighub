package api

// GET /api/v1/user/notifications?summary=true: cuánto espera a quien llama, por tipo y por proyecto, para que un agente sepa
// qué mirar sin leer toda la bandeja. Cuenta lo mismo que la lista, con sus permisos y filtros: lo sin leer y no pospuesto.

import "jighub/internal/conv"

type noticeSummaryJSON struct {
	Total     int            `json:"total"`
	ByType    map[string]int `json:"by_type"`
	ByProject map[string]int `json:"by_project"`
	Truncated bool           `json:"truncated,omitempty"` // hay más de lo que se llegó a contar
}

func summarizeNotices(list []notificationJSON, truncated bool) noticeSummaryJSON {
	out := noticeSummaryJSON{ByType: map[string]int{}, ByProject: map[string]int{}, Truncated: truncated}
	for _, n := range list {
		if n.State != "nueva" || n.SnoozedUntil != nil {
			continue
		}
		out.Total++
		out.ByType[conv.NoticeType(n.Kind)]++
		if n.Project != "" {
			out.ByProject[n.Project]++
		}
	}
	return out
}
