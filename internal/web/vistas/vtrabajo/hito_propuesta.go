package vtrabajo

import (
	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
	"strings"
)

func milestoneProposalCounts(m issues.MilestoneProposals) string {
	return vbase.Plural(m.Open, "abierta", "abiertas") + ", " + vbase.Plural(m.Merged, "unida", "unidas") + ", " + vbase.Plural(m.Closed, "cerrada sin unir", "cerradas sin unir")
}

func milestoneProposalState(p issues.MilestoneProposal) string {
	switch {
	case p.State == "merged":
		return "unida"
	case p.State == "closed":
		return "cerrada sin unir"
	case p.Draft:
		return "borrador"
	}
	return "abierta"
}

// quoteTitle pone comillas a un título con espacios dentro de una búsqueda.
func quoteTitle(t string) string {
	if strings.ContainsAny(t, " \t") {
		return `"` + t + `"`
	}
	return t
}
