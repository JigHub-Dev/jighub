package vtrabajo

import (
	"context"
	"jighub/internal/issues"
	"jighub/internal/textos"
	"strings"
)

func milestoneProposalCounts(ctx context.Context, m issues.MilestoneProposals) string {
	return textos.IssuesTProposalsOpen.T(ctx, m.Open) + ", " + textos.IssuesTProposalsMerged.T(ctx, m.Merged) + ", " + textos.IssuesTProposalsClosed.T(ctx, m.Closed)
}

func milestoneProposalState(ctx context.Context, p issues.MilestoneProposal) string {
	switch {
	case p.State == "merged":
		return textos.IssuesTProposalMerged.T(ctx)
	case p.State == "closed":
		return textos.IssuesTProposalClosed.T(ctx)
	case p.Draft:
		return textos.IssuesTProposalDraft.T(ctx)
	}
	return textos.IssuesTProposalOpen.T(ctx)
}

// quoteTitle pone comillas a un título con espacios dentro de una búsqueda.
func quoteTitle(t string) string {
	if strings.ContainsAny(t, " \t") {
		return `"` + t + `"`
	}
	return t
}
