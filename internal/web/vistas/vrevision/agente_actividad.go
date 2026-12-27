package vrevision

import (
	"context"
	"jighub/internal/bitacora"
	"jighub/internal/idioma"
	"jighub/internal/textos"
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

var activityKindLabels = map[string]idioma.Texto{
	bitacora.Change: textos.RevisionAgentesActividadCambios, bitacora.Proposal: textos.RevisionAgentesActividadPropuestas, bitacora.Issue: textos.RevisionAgentesActividadIssues, bitacora.Discussion: textos.RevisionAgentesActividadDiscusiones,
	bitacora.Comment: textos.RevisionAgentesActividadComentarios, bitacora.Run: textos.RevisionAgentesActividadEjecuciones, bitacora.Audit: textos.RevisionAgentesActividadAuditoria,
}

// cifraMiles es vbase.TokenCount con el separador del idioma.
func cifraMiles(ctx context.Context, n int64) string {
	s := vbase.TokenCount(n)
	if idioma.Actual(ctx) != idioma.ES {
		s = strings.ReplaceAll(s, ".", ",")
	}
	return s
}

// activityCommentedOn traduce dónde se comentó (bitacora.commentedOn).
var activityCommentedOn = map[string]idioma.Texto{
	"en un cambio": textos.EnjambreAgentesEnUnCambio, "en un issue": textos.EnjambreAgentesEnUnIssue, "en una propuesta": textos.EnjambreAgentesEnUnaPropuesta,
	"en una discusión": textos.EnjambreAgentesEnUnaDiscusion, "en la wiki": textos.EnjambreAgentesEnLaWiki,
}

// activityTitle es la línea principal de una acción.
func activityTitle(ctx context.Context, e bitacora.Entry) string {
	switch e.Kind {
	case bitacora.Audit:
		return vbase.AuditLabelIn(ctx, e.Title)
	case bitacora.Comment:
		where := e.Title // bitacora lo trae en español, que es lo que da la API
		if t, ok := activityCommentedOn[where]; ok {
			where = t.T(ctx)
		}
		return textos.RevisionAgentesActividadComento.T(ctx, where)
	}
	return e.Title
}

func activityDetail(ctx context.Context, e bitacora.Entry) string {
	where := e.Project
	if where == "" {
		where = e.Org
	}
	var kind string
	if l, ok := activityKindLabels[e.Kind]; ok {
		kind = l.T(ctx)
	}
	var out []string
	for _, x := range []string{idioma.DiaHora(ctx, e.At.Local()), kind, where, e.Ref} {
		if x != "" {
			out = append(out, x)
		}
	}
	return strings.Join(out, " · ")
}

func activitySummaryLine(ctx context.Context, counts []bitacora.Count, labels map[string]idioma.Texto) string {
	var out []string
	for _, c := range counts {
		name := c.Name
		if l, ok := labels[name]; ok {
			name = l.T(ctx)
		}
		out = append(out, name+": "+cifraMiles(ctx, int64(c.N)))
	}
	return strings.Join(out, " · ")
}
