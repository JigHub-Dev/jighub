package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"strings"
)

// OrgHealthVM es la pantalla.
type OrgHealthVM struct {
	Page
	Org store.Organization
	H   community.OrgHealth
}

func orgHealthMissing(ctx context.Context, p community.ProjectHealth) string {
	if len(p.Missing) == 0 {
		return textos.OrgFNothingMissing.T(ctx)
	}
	labels := make([]string, len(p.Missing))
	for i, m := range p.Missing {
		labels[i] = m.Label
	}
	return textos.OrgFMissing.T(ctx, strings.Join(labels, ", "))
}
