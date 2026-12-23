package vrevision

import (
	"jighub/internal/bitacora"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

// AgentActivityVM es la página de actividad de un agente.
type AgentActivityVM struct {
	vbase.Page
	Handle, Base, Back      string
	From, To, Project, Kind string
	Report                  bitacora.Report
	Problem                 string
}

var activityKindLabels = map[string]string{
	bitacora.Change: "Cambios", bitacora.Proposal: "Propuestas", bitacora.Issue: "Issues", bitacora.Discussion: "Discusiones",
	bitacora.Comment: "Comentarios", bitacora.Run: "Ejecuciones", bitacora.Audit: "Auditoría",
}

// activityTitle es la línea principal de una acción.
func activityTitle(e bitacora.Entry) string {
	switch e.Kind {
	case bitacora.Audit:
		return vbase.AuditLabel(e.Title)
	case bitacora.Comment:
		return "Comentó " + e.Title
	}
	return e.Title
}

func activityDetail(e bitacora.Entry) string {
	where := e.Project
	if where == "" {
		where = e.Org
	}
	var out []string
	for _, x := range []string{vbase.FechaHora(e.At), activityKindLabels[e.Kind], where, e.Ref} {
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, " · ")
}

func activitySummaryLine(counts []bitacora.Count, labels map[string]string) string {
	var out []string
	for _, c := range counts {
		name := c.Name
		if l := labels[name]; l != "" {
			name = l
		}
		out = append(out, name+": "+vbase.TokenCount(int64(c.N)))
	}
	return strings.Join(out, " · ")
}
